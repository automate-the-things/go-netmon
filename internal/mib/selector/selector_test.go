package selector

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/mib"
	"github.com/jeremyhahn/go-netmon/internal/mib/storage"
)

func setupTestStorage(t *testing.T) (*storage.Storage, func()) {
	tmpDir := filepath.Join(os.TempDir(), "selector_test")
	os.RemoveAll(tmpDir)

	store, err := storage.New(tmpDir)
	if err != nil {
		t.Fatalf("Failed to create storage: %v", err)
	}

	cleanup := func() {
		store.Close()
		os.RemoveAll(tmpDir)
	}

	return store, cleanup
}

func createTestOIDs() []*mib.OIDMetadata {
	return []*mib.OIDMetadata{
		{
			OID:       "1.3.6.1.2.1.1.1.0",
			Name:      "sysDescr",
			Module:    "SNMPv2-MIB",
			Type:      "OctetString",
			Access:    "read-only",
			Status:    "current",
			IsScalar:  true,
			Pollable:  true,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
			Tags:      make(map[string]string),
		},
		{
			OID:       "1.3.6.1.2.1.1.3.0",
			Name:      "sysUpTime",
			Module:    "SNMPv2-MIB",
			Type:      "TimeTicks",
			Access:    "read-only",
			Status:    "current",
			IsScalar:  true,
			Pollable:  true,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
			Tags:      make(map[string]string),
		},
		{
			OID:       "1.3.6.1.2.1.2.1.0",
			Name:      "ifNumber",
			Module:    "IF-MIB",
			Type:      "Integer32",
			Access:    "read-only",
			Status:    "current",
			IsScalar:  true,
			Pollable:  true,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
			Tags:      make(map[string]string),
		},
		{
			OID:       "1.3.6.1.2.1.2.2",
			Name:      "ifTable",
			Module:    "IF-MIB",
			Type:      "Table",
			Access:    "not-accessible",
			Status:    "current",
			IsTable:   true,
			Pollable:  false,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
			Tags:      make(map[string]string),
		},
		{
			OID:       "1.3.6.1.2.1.2.2.1.10",
			Name:      "ifInOctets",
			Module:    "IF-MIB",
			Type:      "Counter32",
			Access:    "read-only",
			Status:    "current",
			IsColumn:  true,
			Pollable:  true,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
			Tags:      make(map[string]string),
		},
	}
}

func TestNew(t *testing.T) {
	store, cleanup := setupTestStorage(t)
	defer cleanup()

	selector := New(store)
	if selector == nil {
		t.Fatal("Expected selector, got nil")
	}
	if selector.storage == nil {
		t.Fatal("Expected storage to be set")
	}
}

func TestSelector_SelectOIDs_NilProfile(t *testing.T) {
	store, cleanup := setupTestStorage(t)
	defer cleanup()

	selector := New(store)
	_, err := selector.SelectOIDs(nil)
	if err == nil {
		t.Error("Expected error for nil profile")
	}
}

func TestSelector_SelectOIDs_DefaultProfile(t *testing.T) {
	store, cleanup := setupTestStorage(t)
	defer cleanup()

	// Store test OIDs
	testOIDs := createTestOIDs()
	for _, oid := range testOIDs {
		if err := store.StoreOID(oid); err != nil {
			t.Fatalf("Failed to store OID: %v", err)
		}
	}

	selector := New(store)
	profile := &DeviceProfile{Name: "default", Modules: []string{"SNMPv2-MIB", "IF-MIB"}}

	oids, err := selector.SelectOIDs(profile)
	if err != nil {
		t.Fatalf("SelectOIDs failed: %v", err)
	}

	if len(oids) == 0 {
		t.Error("Expected OIDs, got none")
	}

	// Should not include table OIDs
	for _, oid := range oids {
		if oid.IsTable {
			t.Errorf("Found table OID %s, should be excluded", oid.Name)
		}
	}

	t.Logf("Selected %d OIDs with default profile", len(oids))
}

func TestSelector_SelectOIDs_WithModuleFilter(t *testing.T) {
	store, cleanup := setupTestStorage(t)
	defer cleanup()

	// Store test OIDs
	testOIDs := createTestOIDs()
	for _, oid := range testOIDs {
		if err := store.StoreOID(oid); err != nil {
			t.Fatalf("Failed to store OID: %v", err)
		}
	}

	selector := New(store)
	profile := &DeviceProfile{
		Name:    "test",
		Modules: []string{"SNMPv2-MIB"},
	}

	oids, err := selector.SelectOIDs(profile)
	if err != nil {
		t.Fatalf("SelectOIDs failed: %v", err)
	}

	// Should only include SNMPv2-MIB OIDs
	for _, oid := range oids {
		if oid.Module != "SNMPv2-MIB" {
			t.Errorf("Found OID from wrong module: %s", oid.Module)
		}
	}

	if len(oids) != 2 {
		t.Errorf("Expected 2 OIDs from SNMPv2-MIB, got %d", len(oids))
	}
}

func TestSelector_SelectOIDs_WithIncludePattern(t *testing.T) {
	store, cleanup := setupTestStorage(t)
	defer cleanup()

	// Store test OIDs
	testOIDs := createTestOIDs()
	for _, oid := range testOIDs {
		if err := store.StoreOID(oid); err != nil {
			t.Fatalf("Failed to store OID: %v", err)
		}
	}

	selector := New(store)
	profile := &DeviceProfile{
		Name:         "test",
		Modules:      []string{"SNMPv2-MIB", "IF-MIB"},
		IncludeNames: []string{"^sys.*"}, // Only include OIDs starting with "sys"
	}

	oids, err := selector.SelectOIDs(profile)
	if err != nil {
		t.Fatalf("SelectOIDs failed: %v", err)
	}

	// Should only include sysDescr and sysUpTime
	for _, oid := range oids {
		if oid.Name != "sysDescr" && oid.Name != "sysUpTime" {
			t.Errorf("Found unexpected OID: %s", oid.Name)
		}
	}

	if len(oids) != 2 {
		t.Errorf("Expected 2 OIDs matching pattern, got %d", len(oids))
	}
}

func TestSelector_SelectOIDs_WithExcludePattern(t *testing.T) {
	store, cleanup := setupTestStorage(t)
	defer cleanup()

	// Store test OIDs
	testOIDs := createTestOIDs()
	for _, oid := range testOIDs {
		if err := store.StoreOID(oid); err != nil {
			t.Fatalf("Failed to store OID: %v", err)
		}
	}

	selector := New(store)
	profile := &DeviceProfile{
		Name:         "test",
		Modules:      []string{"SNMPv2-MIB"},
		ExcludeNames: []string{".*UpTime.*"}, // Exclude UpTime OIDs
	}

	oids, err := selector.SelectOIDs(profile)
	if err != nil {
		t.Fatalf("SelectOIDs failed: %v", err)
	}

	// Should not include sysUpTime
	for _, oid := range oids {
		if oid.Name == "sysUpTime" {
			t.Error("Found excluded OID: sysUpTime")
		}
	}

	if len(oids) != 1 {
		t.Errorf("Expected 1 OID after exclusion, got %d", len(oids))
	}
}

func TestSelector_SelectOIDs_WithMaxLimit(t *testing.T) {
	store, cleanup := setupTestStorage(t)
	defer cleanup()

	// Store test OIDs
	testOIDs := createTestOIDs()
	for _, oid := range testOIDs {
		if err := store.StoreOID(oid); err != nil {
			t.Fatalf("Failed to store OID: %v", err)
		}
	}

	selector := New(store)
	profile := &DeviceProfile{
		Name:    "test",
		Modules: []string{"SNMPv2-MIB", "IF-MIB"},
		MaxOIDs: 2,
	}

	oids, err := selector.SelectOIDs(profile)
	if err != nil {
		t.Fatalf("SelectOIDs failed: %v", err)
	}

	if len(oids) > 2 {
		t.Errorf("Expected max 2 OIDs, got %d", len(oids))
	}
}

func TestSelector_GetStatistics(t *testing.T) {
	store, cleanup := setupTestStorage(t)
	defer cleanup()

	// Store test OIDs
	testOIDs := createTestOIDs()
	for _, oid := range testOIDs {
		if err := store.StoreOID(oid); err != nil {
			t.Fatalf("Failed to store OID: %v", err)
		}
	}

	selector := New(store)
	profile := &DeviceProfile{Name: "default", Modules: []string{"SNMPv2-MIB", "IF-MIB"}}

	stats, err := selector.GetStatistics(profile)
	if err != nil {
		t.Fatalf("GetStatistics failed: %v", err)
	}

	if stats.TotalOIDs == 0 {
		t.Error("Expected OIDs in statistics")
	}

	if len(stats.ByModule) == 0 {
		t.Error("Expected module statistics")
	}

	t.Logf("Statistics:\n%s", stats.String())
}
