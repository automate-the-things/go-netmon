package selector

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/mib/storage"
)

// unreadableStore returns an open store whose table files are damaged on disk,
// so that every read of a stored record fails.
func unreadableStore(t *testing.T) *storage.Storage {
	t.Helper()

	dir := t.TempDir()
	open := func() *storage.Storage {
		store, err := storage.New(dir)
		if err != nil {
			t.Fatalf("open store: %v", err)
		}
		return store
	}

	store := open()
	for _, oid := range createTestOIDs() {
		if err := store.StoreOID(oid); err != nil {
			t.Fatalf("StoreOID: %v", err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	// Reopening replays the log into a table file.
	if err := open().Close(); err != nil {
		t.Fatal(err)
	}

	tables, err := filepath.Glob(filepath.Join(dir, "*.sst"))
	if err != nil || len(tables) == 0 {
		t.Fatalf("no table files to damage (err %v)", err)
	}
	for _, table := range tables {
		info, err := os.Stat(table)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(table, make([]byte, info.Size()), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	store = open()
	t.Cleanup(func() { _ = store.Close() })
	return store
}

// TestSelectOIDsReportsAReadFailure: a module that cannot be read must not look
// like a module with nothing to poll.
func TestSelectOIDsReportsAReadFailure(t *testing.T) {
	oids, err := New(unreadableStore(t)).SelectOIDs(&DeviceProfile{Name: "test", Modules: []string{"IF-MIB"}})
	if err == nil {
		t.Fatalf("a failing store selected %d objects and no error", len(oids))
	}
	if oids != nil {
		t.Errorf("%d objects came back with the error", len(oids))
	}
}

// TestSelectOIDsAcceptsAModuleThatIsNotLoaded: absence is not a failure.
func TestSelectOIDsAcceptsAModuleThatIsNotLoaded(t *testing.T) {
	store, cleanup := setupTestStorage(t)
	defer cleanup()

	oids, err := New(store).SelectOIDs(&DeviceProfile{Name: "test", Modules: []string{"NO-SUCH-MIB"}})
	if err != nil || len(oids) != 0 {
		t.Errorf("SelectOIDs = %d objects, %v; want none and no error", len(oids), err)
	}
}
