package loader

import (
	"errors"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/mib"
)

// TestEnsureModuleRetriesAModuleStoredInPart: a module missing an object is not
// loaded, so the next request for it has to parse and store it again.
func TestEnsureModuleRetriesAModuleStoredInPart(t *testing.T) {
	mibs := t.TempDir()
	writeMIB(t, mibs, "FIXTURE-MIB", fixtureMIB)
	l, _ := newLoader(t, nil, mibs)
	store := l.GetStorage()

	errStore := errors.New("injected store failure")
	l.storeOID = func(meta *mib.OIDMetadata) error {
		if meta.Name == "fixtureScalar" {
			return errStore
		}
		return store.StoreOID(meta)
	}

	before := l.Revision()
	err := l.EnsureModule("FIXTURE-MIB")
	var loadErr *ModuleLoadError
	if !errors.As(err, &loadErr) || !errors.Is(err, errStore) {
		t.Errorf("EnsureModule = %v, want a *ModuleLoadError carrying the store failure", err)
	}
	if l.HasModule("FIXTURE-MIB") {
		t.Error("a module stored in part is recorded as loaded")
	}
	if l.Revision() == before {
		t.Error("the store changed and the revision did not")
	}
	if _, err := store.GetOIDByName("FIXTURE-MIB", "fixtureMIB"); err != nil {
		t.Errorf("the objects that could be stored are missing: %v", err)
	}

	// An object the next parse no longer produces must not outlive the retry.
	if err := store.StoreOID(&mib.OIDMetadata{OID: "1.3.6.1.4.1.999999.9", Name: "gone", Module: "FIXTURE-MIB"}); err != nil {
		t.Fatal(err)
	}

	l.storeOID = store.StoreOID
	if err := l.EnsureModule("FIXTURE-MIB"); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if !l.HasModule("FIXTURE-MIB") {
		t.Error("the retried module is not recorded as loaded")
	}
	if _, err := store.GetOIDByName("FIXTURE-MIB", "fixtureScalar"); err != nil {
		t.Errorf("the next EnsureModule did not store the missing object: %v", err)
	}
	if _, err := store.GetOIDByName("FIXTURE-MIB", "gone"); err == nil {
		t.Error("an object left by the failed load survived the retry")
	}
}
