package storage

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cockroachdb/pebble"
	"github.com/cockroachdb/pebble/vfs"
	"github.com/cockroachdb/pebble/vfs/errorfs"
)

// crashStore is a store on a filesystem that can lose power. Pebble ends the
// process when a commit fails, so what a failed write leaves behind is what the
// next start finds on the disk.
type crashStore struct {
	*Storage

	mem *vfs.MemFS

	// writesLeft counts down the log writes that still reach the disk. The
	// power is out once it is negative; nothing after that is kept.
	armed      atomic.Bool
	writesLeft atomic.Int64

	deviceID, profileID, mibID int64
}

func newCrashStore(t *testing.T) *crashStore {
	t.Helper()

	c := &crashStore{mem: vfs.NewStrictMem()}
	c.open(t)
	t.Cleanup(func() { _ = c.Close() })

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("seed the store: %v", err)
		}
	}
	ctx := t.Context()
	device := &Device{Name: "sw1", Address: "192.0.2.1", SNMPVersion: pollableVersion}
	profile := &DeviceProfile{Name: "switches"}
	mib := &MIB{Name: "IF-MIB"}
	must(c.CreateDevice(ctx, device))
	must(c.CreateDeviceProfile(ctx, profile))
	must(c.CreateMIB(ctx, mib))
	must(c.AssignMIBToDevice(ctx, device.ID, mib.ID))
	must(c.AssignMIBToProfile(ctx, profile.ID, mib.ID))
	must(c.AssignProfileToDevice(ctx, device.ID, profile.ID))
	c.deviceID, c.profileID, c.mibID = device.ID, profile.ID, mib.ID

	// Pebble syncs its own directory; the entry for it belongs to the parent.
	root, err := c.mem.OpenDir("/")
	must(err)
	must(root.Sync())
	must(root.Close())
	return c
}

func (c *crashStore) open(t *testing.T) {
	t.Helper()

	fs := errorfs.Wrap(c.mem, errorfs.InjectorFunc(func(op errorfs.Op, path string) error {
		if c.armed.Load() && op == errorfs.OpFileWrite && strings.HasSuffix(path, ".log") &&
			c.writesLeft.Add(-1) < 0 {
			c.mem.SetIgnoreSyncs(true)
		}
		return nil
	}))
	db, err := pebble.Open("webui", &pebble.Options{FS: fs})
	if err != nil {
		t.Fatalf("open in-memory store: %v", err)
	}
	c.Storage = &Storage{db: db, path: "webui"}
}

// cutPowerAfter keeps the next writes log writes and loses every later one.
func (c *crashStore) cutPowerAfter(writes int64) {
	c.writesLeft.Store(writes)
	c.armed.Store(true)
}

// powerIsOut tells whether the store has used up the writes of cutPowerAfter.
func (c *crashStore) powerIsOut() bool {
	return c.armed.Load() && c.writesLeft.Load() < 0
}

// restart cuts the power, if it is still on, before it closes the store, and
// opens the store again with only what had reached the disk.
func (c *crashStore) restart(t *testing.T) {
	t.Helper()

	c.mem.SetIgnoreSyncs(true)
	if err := c.Close(); err != nil {
		t.Fatalf("close the store: %v", err)
	}
	c.armed.Store(false)
	c.mem.ResetToSyncedState()
	c.mem.SetIgnoreSyncs(false)
	c.open(t)
}

// contents returns every key of the store with its value.
func (c *crashStore) contents(t *testing.T) map[string]string {
	t.Helper()

	iter, err := c.db.NewIter(nil)
	if err != nil {
		t.Fatalf("read the store: %v", err)
	}
	rows := make(map[string]string)
	for iter.First(); iter.Valid(); iter.Next() {
		rows[string(iter.Key())] = string(iter.Value())
	}
	if err := iter.Close(); err != nil {
		t.Fatalf("read the store: %v", err)
	}
	return rows
}

// deletedKeys is what each of crashDeletes covers: the record, its name and two
// assignments.
const deletedKeys = 4

var crashDeletes = []struct {
	name   string
	remove func(context.Context, *crashStore) error
}{
	{"DeleteMIB", func(ctx context.Context, c *crashStore) error { return c.DeleteMIB(ctx, c.mibID) }},
	{"DeleteDeviceProfile", func(ctx context.Context, c *crashStore) error {
		return c.DeleteDeviceProfile(ctx, c.profileID)
	}},
	{"DeleteDevice", func(ctx context.Context, c *crashStore) error { return c.DeleteDevice(ctx, c.deviceID) }},
}

// A delete that has returned is on the disk: a power loss right after it does
// not bring the record back.
func TestReturnedDeleteSurvivesPowerLoss(t *testing.T) {
	for _, tt := range crashDeletes {
		t.Run(tt.name, func(t *testing.T) {
			c := newCrashStore(t)
			before := c.contents(t)

			if err := tt.remove(t.Context(), c); err != nil {
				t.Fatalf("delete: %v", err)
			}
			deleted := c.contents(t)
			if got := len(before) - len(deleted); got != deletedKeys {
				t.Fatalf("the delete removed %d keys, want %d", got, deletedKeys)
			}

			c.restart(t)
			if after := c.contents(t); !maps.Equal(after, deleted) {
				t.Errorf("after the power loss the store has %d keys, want the %d the delete left",
					len(after), len(deleted))
			}
		})
	}
}

// A delete whose write fails, at whatever point, leaves every key of the record
// as it was: never a record without its name index or its assignments.
func TestDeleteIsAllOrNothing(t *testing.T) {
	for _, tt := range crashDeletes {
		for writes := range int64(deletedKeys) {
			t.Run(fmt.Sprintf("%s/power lost after %d writes", tt.name, writes), func(t *testing.T) {
				c := newCrashStore(t)
				before := c.contents(t)

				c.cutPowerAfter(writes)
				if err := tt.remove(t.Context(), c); err != nil {
					t.Fatalf("delete: %v", err)
				}
				returnedInTime := !c.powerIsOut()
				deleted := c.contents(t)
				if got := len(before) - len(deleted); got != deletedKeys {
					t.Fatalf("the delete removed %d keys, want %d", got, deletedKeys)
				}

				c.restart(t)
				after := c.contents(t)
				if returnedInTime {
					if !maps.Equal(after, deleted) {
						t.Errorf("the store has %d keys, want the %d the returned delete left", len(after), len(deleted))
					}
					return
				}
				if maps.Equal(after, before) || (writes > 0 && maps.Equal(after, deleted)) {
					return
				}
				for key := range before {
					if _, kept := after[key]; !kept {
						t.Errorf("the failed delete lost %s", key)
					}
				}
			})
		}
	}
}
