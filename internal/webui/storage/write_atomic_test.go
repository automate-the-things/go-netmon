package storage

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"testing"
)

// separateWrites is one more than the writes after which a power loss can
// interrupt a create or a rename that writes its keys one by one.
const separateWrites = 3

// recordRows is the content of the store without the ID counters: a create that
// fails may skip an ID.
func recordRows(t *testing.T, c *crashStore) map[string]string {
	t.Helper()

	rows := c.contents(t)
	maps.DeleteFunc(rows, func(key, _ string) bool { return strings.HasPrefix(key, PrefixCounter) })
	return rows
}

var crashCreates = []struct {
	name   string
	create func(context.Context, *crashStore) error
}{
	{"CreateDevice", func(ctx context.Context, c *crashStore) error {
		return c.CreateDevice(ctx, &Device{Name: "sw2", Address: "192.0.2.2", SNMPVersion: pollableVersion})
	}},
	{"CreateDeviceProfile", func(ctx context.Context, c *crashStore) error {
		return c.CreateDeviceProfile(ctx, &DeviceProfile{Name: "routers"})
	}},
	{"CreateMIB", func(ctx context.Context, c *crashStore) error {
		return c.CreateMIB(ctx, &MIB{Name: "IP-MIB"})
	}},
}

// A create whose write fails, at whatever point, leaves neither the record nor
// its name, and the name can be used again.
func TestCreateIsAllOrNothing(t *testing.T) {
	for _, tt := range crashCreates {
		for writes := range int64(separateWrites) {
			t.Run(fmt.Sprintf("%s/power lost after %d writes", tt.name, writes), func(t *testing.T) {
				c := newCrashStore(t)
				before := recordRows(t, c)

				c.cutPowerAfter(writes)
				if err := tt.create(t.Context(), c); err != nil {
					t.Fatalf("create: %v", err)
				}
				returnedInTime := !c.powerIsOut()
				created := recordRows(t, c)
				if got := len(created) - len(before); got != 2 {
					t.Fatalf("the create added %d keys, want the record and its name", got)
				}

				c.restart(t)
				after := recordRows(t, c)
				if maps.Equal(after, created) && writes > 0 {
					return
				}
				if returnedInTime {
					t.Fatal("the store lost a create that had returned")
				}
				for key := range after {
					if _, existed := before[key]; !existed {
						t.Errorf("the failed create left %s", key)
					}
				}

				if err := tt.create(t.Context(), c); err != nil {
					t.Fatalf("create again after the failed write: %v", err)
				}
				if got := len(recordRows(t, c)) - len(before); got != 2 {
					t.Errorf("the store has %d more keys than before both creates, want 2", got)
				}
			})
		}
	}
}

var crashRenames = []struct {
	name   string
	rename func(context.Context, *crashStore) error
}{
	{"UpdateDevice", func(ctx context.Context, c *crashStore) error {
		return c.UpdateDevice(ctx, &Device{
			ID: c.deviceID, Name: "sw1-new", Address: "192.0.2.1", SNMPVersion: pollableVersion,
		})
	}},
	{"UpdateDeviceProfile", func(ctx context.Context, c *crashStore) error {
		return c.UpdateDeviceProfile(ctx, &DeviceProfile{ID: c.profileID, Name: "switches-new"})
	}},
}

// A rename whose write fails, at whatever point, leaves the old name and the
// old record as they were, and can be repeated.
func TestRenameIsAllOrNothing(t *testing.T) {
	for _, tt := range crashRenames {
		for writes := range int64(separateWrites) {
			t.Run(fmt.Sprintf("%s/power lost after %d writes", tt.name, writes), func(t *testing.T) {
				c := newCrashStore(t)
				before := c.contents(t)

				c.cutPowerAfter(writes)
				if err := tt.rename(t.Context(), c); err != nil {
					t.Fatalf("rename: %v", err)
				}
				returnedInTime := !c.powerIsOut()
				renamed := c.contents(t)
				if len(renamed) != len(before) || maps.Equal(renamed, before) {
					t.Fatalf("the rename left %d keys, want %d with a new name", len(renamed), len(before))
				}

				c.restart(t)
				after := c.contents(t)
				if maps.Equal(after, renamed) && writes > 0 {
					return
				}
				if returnedInTime {
					t.Fatal("the store lost a rename that had returned")
				}
				for key, value := range before {
					if after[key] != value {
						t.Errorf("the failed rename changed %s", key)
					}
				}
				for key := range after {
					if _, existed := before[key]; !existed {
						t.Errorf("the failed rename left %s", key)
					}
				}

				if err := tt.rename(t.Context(), c); err != nil {
					t.Fatalf("rename again after the failed write: %v", err)
				}
				if !maps.Equal(c.contents(t), renamed) {
					t.Error("the repeated rename did not store what the first one did")
				}
			})
		}
	}
}
