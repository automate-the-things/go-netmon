package provider

import (
	"reflect"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/mib"
	"github.com/jeremyhahn/go-netmon/internal/mib/storage"
	"github.com/jeremyhahn/go-netmon/internal/webui/api"
)

// TestGetMIBReportsEveryObjectField: an object carries all the metadata the store holds for it, pollable included.
func TestGetMIBReportsEveryObjectField(t *testing.T) {
	store, err := storage.New(t.TempDir())
	if err != nil {
		t.Fatalf("storage.New: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	if err = store.StoreModule(&mib.ModuleInfo{Name: "TEST-MIB", Description: "A test module"}); err != nil {
		t.Fatalf("StoreModule: %v", err)
	}
	// No real object is a scalar, a column and a table at once: each flag is set so that a dropped one shows.
	if err = store.StoreOID(&mib.OIDMetadata{
		OID: "1.3.6.1.4.1.99999.1.1.1", Name: "testObject", Module: "TEST-MIB",
		Type: "Integer32", Description: "A test object", Units: "seconds", Pollable: true,
		Access: "read-only", Status: "current", DisplayHint: "d-2",
		EnumValues: map[int64]string{1: "up", 2: "down"},
		IsScalar:   true, IsColumn: true, IsTable: true, IsIndex: true,
		TableOID: "1.3.6.1.4.1.99999.1", Index: []string{"testIndex"},
	}); err != nil {
		t.Fatalf("StoreOID: %v", err)
	}

	got, err := NewMIBProvider(nil, store).GetMIB("TEST-MIB")
	if err != nil {
		t.Fatalf("GetMIB: %v", err)
	}

	want := &api.MIBDetail{
		Name: "TEST-MIB", Description: "A test module",
		Objects: []api.MIBObject{{
			OID: "1.3.6.1.4.1.99999.1.1.1", Name: "testObject",
			Type: "Integer32", Description: "A test object", Unit: "seconds", Pollable: true,
			Access: "read-only", Status: "current", DisplayHint: "d-2",
			EnumValues: map[int64]string{1: "up", 2: "down"},
			IsScalar:   true, IsColumn: true, IsTable: true, IsIndex: true,
			TableOID: "1.3.6.1.4.1.99999.1", Index: []string{"testIndex"},
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("GetMIB = %+v, want %+v", got, want)
	}

	// A field added to the wire form later must be added here as well.
	object := reflect.ValueOf(want.Objects[0])
	for i := range object.NumField() {
		if object.Field(i).IsZero() {
			t.Errorf("this test does not check MIBObject.%s", object.Type().Field(i).Name)
		}
	}
}

func TestGetMIBRefusesAnUnknownModule(t *testing.T) {
	store, err := storage.New(t.TempDir())
	if err != nil {
		t.Fatalf("storage.New: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	if _, err := NewMIBProvider(nil, store).GetMIB("NO-SUCH-MIB"); err == nil {
		t.Error("GetMIB of an unknown module succeeded")
	}
}
