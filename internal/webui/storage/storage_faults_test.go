package storage

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/cockroachdb/pebble"
	"github.com/cockroachdb/pebble/vfs"
	"github.com/cockroachdb/pebble/vfs/errorfs"
)

// A read that fails partway through a scan must reach the caller. These tests
// run on an in-memory filesystem that fails reads of one chosen table file.

// faultyStore is a store whose join rows live in one table file per prefix, so
// that a test can fail the scan of one prefix and leave every other read alone.
type faultyStore struct {
	*Storage

	deviceID, profileID   int64
	directMIB, profileMIB int64

	tables  map[string]string // key prefix -> table file name
	failing atomic.Pointer[string]
}

// failReads makes every read of the table holding prefix fail.
func (f *faultyStore) failReads(t *testing.T, prefix string) {
	t.Helper()

	table, ok := f.tables[prefix]
	if !ok {
		t.Fatalf("no table holds %q", prefix)
	}
	f.failing.Store(&table)
}

// restoreReads ends the fault.
func (f *faultyStore) restoreReads() { f.failing.Store(nil) }

// newFaultyStore stores one device with a direct MIB and a profile that
// carries another MIB.
func newFaultyStore(t *testing.T) *faultyStore {
	t.Helper()

	f := &faultyStore{tables: make(map[string]string)}
	mem := vfs.NewMem()
	fs := errorfs.Wrap(mem, errorfs.InjectorFunc(func(op errorfs.Op, path string) error {
		table := f.failing.Load()
		if table != nil && op.OpKind() == errorfs.OpKindRead && filepath.Base(path) == *table {
			return errorfs.ErrInjected
		}
		return nil
	}))

	// Without a cache every read reaches the filesystem, and can fail.
	cache := pebble.NewCache(0)
	defer cache.Unref()

	// A compaction would merge the tables the tests tell apart.
	db, err := pebble.Open("webui", &pebble.Options{FS: fs, Cache: cache, DisableAutomaticCompactions: true})
	if err != nil {
		t.Fatalf("open in-memory store: %v", err)
	}
	f.Storage = &Storage{db: db, path: "webui"}
	t.Cleanup(func() {
		f.restoreReads() // so the close can complete
		_ = f.Close()
	})

	tableFiles := func() []string {
		names, err := mem.List("webui")
		if err != nil {
			t.Fatalf("list the store: %v", err)
		}
		return slices.DeleteFunc(names, func(name string) bool { return !strings.HasSuffix(name, ".sst") })
	}
	// flush moves what was written since the last call into a table of its own
	// and returns that table's file name.
	flush := func() string {
		before := tableFiles()
		if err := db.Flush(); err != nil {
			t.Fatalf("flush: %v", err)
		}
		added := slices.DeleteFunc(tableFiles(), func(name string) bool { return slices.Contains(before, name) })
		if len(added) != 1 {
			t.Fatalf("flush wrote tables %v, want one", added)
		}
		return added[0]
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("seed the store: %v", err)
		}
	}

	ctx := context.Background()
	device := &Device{Name: "sw1", Address: "192.0.2.1", SNMPVersion: pollableVersion}
	profile := &DeviceProfile{Name: "switches"}
	direct := &MIB{Name: "SNMPv2-MIB"}
	inherited := &MIB{Name: "IF-MIB"}
	must(f.CreateDevice(ctx, device))
	must(f.CreateDeviceProfile(ctx, profile))
	must(f.CreateMIB(ctx, direct))
	must(f.CreateMIB(ctx, inherited))
	f.deviceID, f.profileID = device.ID, profile.ID
	f.directMIB, f.profileMIB = direct.ID, inherited.ID
	records := flush()
	for _, prefix := range []string{PrefixDevice, PrefixProfile, PrefixMIB} {
		f.tables[prefix] = records
	}

	// Looking up a key opens the next table in key order when no table holds the
	// key. This one stands between the MIB records and the profile join rows, so
	// that reading a MIB record never touches the latter.
	must(db.Set([]byte("mib;"), nil, pebble.Sync))
	flush()

	must(f.AssignMIBToDevice(ctx, f.deviceID, f.directMIB))
	f.tables[PrefixDevMIB] = flush()
	must(f.AssignProfileToDevice(ctx, f.deviceID, f.profileID))
	f.tables[PrefixDevProf] = flush()
	must(f.AssignMIBToProfile(ctx, f.profileID, f.profileMIB))
	f.tables[PrefixProfMIB] = flush()

	return f
}

// requireInjected fails unless err carries the injected read failure.
func requireInjected(t *testing.T, err error) {
	t.Helper()

	if err == nil {
		t.Fatal("a failing read was reported as success")
	}
	if !strings.Contains(err.Error(), errorfs.ErrInjected.Error()) {
		t.Fatalf("error %q does not carry the read failure", err)
	}
}

// requireNoRows fails if any key under prefix ends in the given record's ID.
func requireNoRows(t *testing.T, s *Storage, prefix string, id int64) {
	t.Helper()

	if err := s.scanPrefix(prefix, func(key string, _ []byte) error {
		if strings.HasSuffix(key, ":"+formatID(id)) {
			t.Errorf("assignment %s was left behind", key)
		}
		return nil
	}); err != nil {
		t.Fatalf("scan %s: %v", prefix, err)
	}
}

// A delete that cannot find every assignment must say so and leave the record
// in place, so that deleting it again finishes the job.
func TestDeleteReportsUnreadableAssignments(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name   string
		prefix string
		remove func(*faultyStore) error
		id     func(*faultyStore) int64
	}{
		{
			"MIB assigned to a device", PrefixDevMIB,
			func(f *faultyStore) error { return f.DeleteMIB(ctx, f.directMIB) },
			func(f *faultyStore) int64 { return f.directMIB },
		},
		{
			"MIB assigned to a profile", PrefixProfMIB,
			func(f *faultyStore) error { return f.DeleteMIB(ctx, f.profileMIB) },
			func(f *faultyStore) int64 { return f.profileMIB },
		},
		{
			"profile assigned to a device", PrefixDevProf,
			func(f *faultyStore) error { return f.DeleteDeviceProfile(ctx, f.profileID) },
			func(f *faultyStore) int64 { return f.profileID },
		},
		{
			"profile carrying a MIB", PrefixProfMIB,
			func(f *faultyStore) error { return f.DeleteDeviceProfile(ctx, f.profileID) },
			func(f *faultyStore) int64 { return f.profileMIB },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFaultyStore(t)

			f.failReads(t, tt.prefix)
			requireInjected(t, tt.remove(f))

			f.restoreReads()
			if err := tt.remove(f); err != nil {
				t.Fatalf("deleting again once reads work: %v", err)
			}
			requireNoRows(t, f.Storage, tt.prefix, tt.id(f))
		})
	}
}

// An update or a delete of a record that cannot be read reports the read
// failure. "not found" would tell the operator that the record is gone.
func TestWritesReportUnreadableRecords(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name     string
		prefix   string
		call     func(*faultyStore) error
		notFound error
	}{
		{"UpdateDevice", PrefixDevice, func(f *faultyStore) error {
			return f.UpdateDevice(ctx, &Device{ID: f.deviceID, Name: "sw1", SNMPVersion: pollableVersion})
		}, ErrDeviceNotFound},
		{"DeleteDevice", PrefixDevice, func(f *faultyStore) error {
			return f.DeleteDevice(ctx, f.deviceID)
		}, ErrDeviceNotFound},
		{"UpdateDeviceProfile", PrefixProfile, func(f *faultyStore) error {
			return f.UpdateDeviceProfile(ctx, &DeviceProfile{ID: f.profileID, Name: "switches"})
		}, ErrProfileNotFound},
		{"DeleteDeviceProfile", PrefixProfile, func(f *faultyStore) error {
			return f.DeleteDeviceProfile(ctx, f.profileID)
		}, ErrProfileNotFound},
		{"UpdateMIBTags", PrefixMIB, func(f *faultyStore) error {
			return f.UpdateMIBTags(ctx, f.directMIB, nil)
		}, ErrMIBNotFound},
		{"DeleteMIB", PrefixMIB, func(f *faultyStore) error {
			return f.DeleteMIB(ctx, f.directMIB)
		}, ErrMIBNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFaultyStore(t)

			f.failReads(t, tt.prefix)
			err := tt.call(f)
			requireInjected(t, err)
			if errors.Is(err, tt.notFound) {
				t.Errorf("error %q says the record is absent", err)
			}

			f.restoreReads()
			if err := tt.call(f); err != nil {
				t.Errorf("the same call once reads work: %v", err)
			}
		})
	}
}

// A refresh of a module whose record is damaged reports that, not a module
// that was never imported.
func TestReplaceMIBContentReportsUnreadableRecord(t *testing.T) {
	ctx := t.Context()
	s := newCatalogStore(t)
	mib := mustCreateMIB(t, s, "IF-MIB")
	if err := s.db.Set([]byte(PrefixMIB+formatID(mib.ID)), []byte("{"), pebble.Sync); err != nil {
		t.Fatalf("damage the record: %v", err)
	}

	_, err := s.ReplaceMIBContent(ctx, "IF-MIB", MIBContent{ObjectCount: 1})

	var storeErr *MIBStoreError
	if !errors.As(err, &storeErr) {
		t.Fatalf("error = %v, want a *MIBStoreError", err)
	}
	if errors.Is(err, ErrMIBNotFound) {
		t.Errorf("error %q says the module is absent", err)
	}
}

// A device whose assignments cannot be read stays whole, so that deleting it
// again finishes the job.
func TestDeleteDeviceReportsUnreadableAssignments(t *testing.T) {
	ctx := context.Background()

	for _, prefix := range []string{PrefixDevMIB, PrefixDevProf} {
		t.Run(prefix, func(t *testing.T) {
			f := newFaultyStore(t)

			f.failReads(t, prefix)
			requireInjected(t, f.DeleteDevice(ctx, f.deviceID))

			f.restoreReads()
			if _, err := f.GetDeviceByName(ctx, "sw1"); err != nil {
				t.Errorf("the device after a failed delete: %v", err)
			}
			direct, all, err := f.GetDeviceMIBsSeparated(ctx, f.deviceID)
			if err != nil {
				t.Fatalf("the MIBs after a failed delete: %v", err)
			}
			if len(direct) != 1 || len(all) != 2 {
				t.Errorf("a failed delete left %d direct and %d MIBs in all, want 1 and 2", len(direct), len(all))
			}

			if err := f.DeleteDevice(ctx, f.deviceID); err != nil {
				t.Fatalf("deleting again once reads work: %v", err)
			}
			if _, err := f.GetDeviceByName(ctx, "sw1"); !errors.Is(err, ErrDeviceNotFound) {
				t.Errorf("the device after the delete: %v, want %v", err, ErrDeviceNotFound)
			}
			for _, join := range []string{PrefixDevMIB, PrefixDevProf} {
				ids, err := f.joinedIDs(join, f.deviceID)
				if err != nil {
					t.Fatalf("scan %s: %v", join, err)
				}
				if len(ids) != 0 {
					t.Errorf("%s rows %v were left behind", join, ids)
				}
			}
		})
	}
}

// A device's MIB list must be whole or an error, whichever of the three scans
// behind it fails.
func TestDeviceMIBsReportUnreadableAssignments(t *testing.T) {
	ctx := context.Background()

	for _, prefix := range []string{PrefixDevMIB, PrefixDevProf, PrefixProfMIB} {
		t.Run(prefix, func(t *testing.T) {
			f := newFaultyStore(t)
			f.failReads(t, prefix)

			mibs, err := f.GetDeviceMIBs(ctx, f.deviceID)
			requireInjected(t, err)
			if mibs != nil {
				t.Errorf("GetDeviceMIBs returned %v alongside an error", mibs)
			}

			direct, all, err := f.GetDeviceMIBsSeparated(ctx, f.deviceID)
			requireInjected(t, err)
			if direct != nil || all != nil {
				t.Errorf("GetDeviceMIBsSeparated returned %v and %v alongside an error", direct, all)
			}

			f.restoreReads()
			direct, all, err = f.GetDeviceMIBsSeparated(ctx, f.deviceID)
			if err != nil {
				t.Fatalf("GetDeviceMIBsSeparated once reads work: %v", err)
			}
			if len(direct) != 1 || len(all) != 2 {
				t.Errorf("got %d direct and %d MIBs in all, want 1 and 2", len(direct), len(all))
			}
		})
	}
}
