package storage

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/cockroachdb/pebble"
)

// Only a module that is not stored is a ModuleNotFoundError; a record that
// cannot be read is not.
func TestGetModuleTellsAMissingModuleFromAFailedRead(t *testing.T) {
	store, err := New(filepath.Join(t.TempDir(), "mibs.db"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if setErr := store.db.Set([]byte(PrefixModule+"BAD-MIB"), []byte("{"), pebble.Sync); setErr != nil {
		t.Fatalf("store the damaged record: %v", setErr)
	}

	var notFound *ModuleNotFoundError
	if _, err = store.GetModule("NO-MIB"); !errors.As(err, &notFound) || err.Error() != "module NO-MIB not found" {
		t.Errorf("a missing module: %v (%T), want ModuleNotFoundError", err, err)
	}
	if _, err = store.GetModule("BAD-MIB"); err == nil || errors.As(err, &notFound) {
		t.Errorf("an unreadable module: %v, want a read failure", err)
	}
}
