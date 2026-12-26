package storage

import (
	"testing"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/mib"
)

func getTestStorage(t *testing.T) (*Storage, func()) {
	// t.TempDir is removed by the framework even if the test panics or fails
	// early, which a manual RemoveAll is not.
	tmpDir := t.TempDir()

	storage, err := New(tmpDir)
	if err != nil {
		t.Fatalf("Failed to create storage: %v", err)
	}

	cleanup := func() {
		_ = storage.Close()
	}

	return storage, cleanup
}

func TestNew(t *testing.T) {
	tmpDir := t.TempDir()

	storage, err := New(tmpDir)
	if err != nil {
		t.Fatalf("Failed to create storage: %v", err)
	}
	defer storage.Close()

	if storage == nil {
		t.Fatal("Expected storage to be created")
	}

	if storage.db == nil {
		t.Error("Expected db to be initialized")
	}
}

func TestStorage_StoreAndGetOID(t *testing.T) {
	storage, cleanup := getTestStorage(t)
	defer cleanup()

	meta := &mib.OIDMetadata{
		OID:         "1.3.6.1.2.1.1.1.0",
		Name:        "sysDescr",
		Module:      "SNMPv2-MIB",
		Type:        "OctetString",
		Access:      "read-only",
		Status:      "current",
		Description: "System description",
		IsScalar:    true,
		Pollable:    true,
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}

	// Store OID
	if err := storage.StoreOID(meta); err != nil {
		t.Fatalf("Failed to store OID: %v", err)
	}

	// Retrieve OID
	retrieved, err := storage.GetOID("1.3.6.1.2.1.1.1.0")
	if err != nil {
		t.Fatalf("Failed to get OID: %v", err)
	}

	if retrieved.Name != "sysDescr" {
		t.Errorf("Expected name 'sysDescr', got '%s'", retrieved.Name)
	}

	if retrieved.Module != "SNMPv2-MIB" {
		t.Errorf("Expected module 'SNMPv2-MIB', got '%s'", retrieved.Module)
	}

	if retrieved.Type != "OctetString" {
		t.Errorf("Expected type 'OctetString', got '%s'", retrieved.Type)
	}
}

func TestStorage_GetOIDByName(t *testing.T) {
	storage, cleanup := getTestStorage(t)
	defer cleanup()

	meta := &mib.OIDMetadata{
		OID:    "1.3.6.1.2.1.1.1.0",
		Name:   "sysDescr",
		Module: "SNMPv2-MIB",
		Type:   "OctetString",
		Access: "read-only",
		Status: "current",
	}

	if err := storage.StoreOID(meta); err != nil {
		t.Fatalf("Failed to store OID: %v", err)
	}

	// Retrieve by name
	retrieved, err := storage.GetOIDByName("SNMPv2-MIB", "sysDescr")
	if err != nil {
		t.Fatalf("Failed to get OID by name: %v", err)
	}

	if retrieved.OID != "1.3.6.1.2.1.1.1.0" {
		t.Errorf("Expected OID '1.3.6.1.2.1.1.1.0', got '%s'", retrieved.OID)
	}
}

func TestStorage_GetOID_NotFound(t *testing.T) {
	storage, cleanup := getTestStorage(t)
	defer cleanup()

	_, err := storage.GetOID("1.2.3.4.5")
	if err == nil {
		t.Error("Expected error for non-existent OID")
	}
}

func TestStorage_ListOIDs(t *testing.T) {
	storage, cleanup := getTestStorage(t)
	defer cleanup()

	// Store multiple OIDs
	oids := []*mib.OIDMetadata{
		{OID: "1.3.6.1.2.1.1.1.0", Name: "sysDescr", Module: "SNMPv2-MIB", Type: "OctetString", Access: "read-only", Status: "current"},
		{OID: "1.3.6.1.2.1.1.3.0", Name: "sysUpTime", Module: "SNMPv2-MIB", Type: "TimeTicks", Access: "read-only", Status: "current"},
		{OID: "1.3.6.1.2.1.2.1.0", Name: "ifNumber", Module: "IF-MIB", Type: "Integer", Access: "read-only", Status: "current"},
	}

	for _, oid := range oids {
		if err := storage.StoreOID(oid); err != nil {
			t.Fatalf("Failed to store OID: %v", err)
		}
	}

	// List all OIDs
	all, err := storage.ListOIDs("")
	if err != nil {
		t.Fatalf("Failed to list OIDs: %v", err)
	}

	if len(all) != 3 {
		t.Errorf("Expected 3 OIDs, got %d", len(all))
	}

	// List with prefix
	sysOIDs, err := storage.ListOIDs("1.3.6.1.2.1.1")
	if err != nil {
		t.Fatalf("Failed to list OIDs with prefix: %v", err)
	}

	if len(sysOIDs) != 2 {
		t.Errorf("Expected 2 OIDs with prefix 1.3.6.1.2.1.1, got %d", len(sysOIDs))
	}
}

func TestStorage_DeleteOID(t *testing.T) {
	storage, cleanup := getTestStorage(t)
	defer cleanup()

	meta := &mib.OIDMetadata{
		OID:    "1.3.6.1.2.1.1.1.0",
		Name:   "sysDescr",
		Module: "SNMPv2-MIB",
		Type:   "OctetString",
		Access: "read-only",
		Status: "current",
	}

	if err := storage.StoreOID(meta); err != nil {
		t.Fatalf("Failed to store OID: %v", err)
	}

	// Delete OID
	if err := storage.DeleteOID("1.3.6.1.2.1.1.1.0"); err != nil {
		t.Fatalf("Failed to delete OID: %v", err)
	}

	// Verify it's gone
	_, err := storage.GetOID("1.3.6.1.2.1.1.1.0")
	if err == nil {
		t.Error("Expected error after deleting OID")
	}

	// Verify name mapping is gone too
	_, err = storage.GetOIDByName("SNMPv2-MIB", "sysDescr")
	if err == nil {
		t.Error("Expected error after deleting OID (name mapping should be gone)")
	}
}

func TestStorage_StoreAndGetModule(t *testing.T) {
	storage, cleanup := getTestStorage(t)
	defer cleanup()

	module := &mib.ModuleInfo{
		Name:         "SNMPv2-MIB",
		Path:         "/usr/share/snmp/mibs/SNMPv2-MIB.txt",
		Organization: "IETF",
		Description:  "SNMPv2 management information base",
		OIDCount:     42,
		LoadedAt:     time.Now(),
	}

	if err := storage.StoreModule(module); err != nil {
		t.Fatalf("Failed to store module: %v", err)
	}

	retrieved, err := storage.GetModule("SNMPv2-MIB")
	if err != nil {
		t.Fatalf("Failed to get module: %v", err)
	}

	if retrieved.Name != "SNMPv2-MIB" {
		t.Errorf("Expected name 'SNMPv2-MIB', got '%s'", retrieved.Name)
	}

	if retrieved.OIDCount != 42 {
		t.Errorf("Expected OID count 42, got %d", retrieved.OIDCount)
	}
}

func TestStorage_ListModules(t *testing.T) {
	storage, cleanup := getTestStorage(t)
	defer cleanup()

	modules := []*mib.ModuleInfo{
		{Name: "SNMPv2-MIB", OIDCount: 42, LoadedAt: time.Now()},
		{Name: "IF-MIB", OIDCount: 28, LoadedAt: time.Now()},
		{Name: "IP-MIB", OIDCount: 35, LoadedAt: time.Now()},
	}

	for _, mod := range modules {
		if err := storage.StoreModule(mod); err != nil {
			t.Fatalf("Failed to store module: %v", err)
		}
	}

	list, err := storage.ListModules()
	if err != nil {
		t.Fatalf("Failed to list modules: %v", err)
	}

	if len(list) != 3 {
		t.Errorf("Expected 3 modules, got %d", len(list))
	}
}

func TestStorage_DeleteModule(t *testing.T) {
	storage, cleanup := getTestStorage(t)
	defer cleanup()

	module := &mib.ModuleInfo{
		Name:     "TEST-MIB",
		OIDCount: 10,
		LoadedAt: time.Now(),
	}

	if err := storage.StoreModule(module); err != nil {
		t.Fatalf("Failed to store module: %v", err)
	}

	if err := storage.DeleteModule("TEST-MIB"); err != nil {
		t.Fatalf("Failed to delete module: %v", err)
	}

	_, err := storage.GetModule("TEST-MIB")
	if err == nil {
		t.Error("Expected error after deleting module")
	}
}

func TestStorage_StoreAndGetTable(t *testing.T) {
	storage, cleanup := getTestStorage(t)
	defer cleanup()

	table := &mib.TableInfo{
		OID:         "1.3.6.1.2.1.2.2",
		Name:        "ifTable",
		Module:      "IF-MIB",
		Description: "Interface table",
		Indexes:     []string{"ifIndex"},
		Columns:     []string{"1.3.6.1.2.1.2.2.1.1", "1.3.6.1.2.1.2.2.1.2"},
		EntryOID:    "1.3.6.1.2.1.2.2.1",
	}

	if err := storage.StoreTable(table); err != nil {
		t.Fatalf("Failed to store table: %v", err)
	}

	retrieved, err := storage.GetTable("IF-MIB", "ifTable")
	if err != nil {
		t.Fatalf("Failed to get table: %v", err)
	}

	if retrieved.Name != "ifTable" {
		t.Errorf("Expected name 'ifTable', got '%s'", retrieved.Name)
	}

	if len(retrieved.Columns) != 2 {
		t.Errorf("Expected 2 columns, got %d", len(retrieved.Columns))
	}
}

func TestStorage_ListTables(t *testing.T) {
	storage, cleanup := getTestStorage(t)
	defer cleanup()

	tables := []*mib.TableInfo{
		{OID: "1.3.6.1.2.1.2.2", Name: "ifTable", Module: "IF-MIB"},
		{OID: "1.3.6.1.2.1.31.1.1", Name: "ifXTable", Module: "IF-MIB"},
	}

	for _, tbl := range tables {
		if err := storage.StoreTable(tbl); err != nil {
			t.Fatalf("Failed to store table: %v", err)
		}
	}

	list, err := storage.ListTables("IF-MIB")
	if err != nil {
		t.Fatalf("Failed to list tables: %v", err)
	}

	if len(list) != 2 {
		t.Errorf("Expected 2 tables, got %d", len(list))
	}
}

func TestStorage_GetPollableOIDs(t *testing.T) {
	storage, cleanup := getTestStorage(t)
	defer cleanup()

	oids := []*mib.OIDMetadata{
		{OID: "1.3.6.1.2.1.1.1.0", Name: "sysDescr", Module: "SNMPv2-MIB", Access: "read-only", Status: "current", IsScalar: true},
		{OID: "1.3.6.1.2.1.1.2.0", Name: "sysObjectID", Module: "SNMPv2-MIB", Access: "not-accessible", Status: "current", IsScalar: true},
		{OID: "1.3.6.1.2.1.1.3.0", Name: "sysUpTime", Module: "SNMPv2-MIB", Access: "read-only", Status: "current", IsScalar: true},
		{OID: "1.3.6.1.2.1.2.1.0", Name: "ifNumber", Module: "IF-MIB", Access: "read-only", Status: "current", IsScalar: true},
	}

	for _, oid := range oids {
		oid.Pollable = oid.IsPollable()
		if err := storage.StoreOID(oid); err != nil {
			t.Fatalf("Failed to store OID: %v", err)
		}
	}

	pollable, err := storage.GetPollableOIDs("SNMPv2-MIB")
	if err != nil {
		t.Fatalf("Failed to get pollable OIDs: %v", err)
	}

	// Should only get sysDescr and sysUpTime (not sysObjectID which is not-accessible)
	if len(pollable) != 2 {
		t.Errorf("Expected 2 pollable OIDs, got %d", len(pollable))
	}
}

func TestStorage_Count(t *testing.T) {
	storage, cleanup := getTestStorage(t)
	defer cleanup()

	// Store some data
	oid := &mib.OIDMetadata{OID: "1.2.3.4", Name: "test", Module: "TEST", Type: "Integer", Access: "read-only", Status: "current"}
	storage.StoreOID(oid)

	module := &mib.ModuleInfo{Name: "TEST-MIB", OIDCount: 1, LoadedAt: time.Now()}
	storage.StoreModule(module)

	table := &mib.TableInfo{OID: "1.2.3", Name: "testTable", Module: "TEST"}
	storage.StoreTable(table)

	oidCount, modCount, tblCount, err := storage.Count()
	if err != nil {
		t.Fatalf("Failed to count: %v", err)
	}

	if oidCount != 1 {
		t.Errorf("Expected 1 OID, got %d", oidCount)
	}

	if modCount != 1 {
		t.Errorf("Expected 1 module, got %d", modCount)
	}

	if tblCount != 1 {
		t.Errorf("Expected 1 table, got %d", tblCount)
	}
}

func TestStorage_Close(t *testing.T) {
	storage, cleanup := getTestStorage(t)
	defer cleanup()

	if err := storage.Close(); err != nil {
		t.Errorf("Failed to close storage: %v", err)
	}

	// Closing again should be safe
	if err := storage.Close(); err != nil {
		t.Errorf("Second close failed: %v", err)
	}
}

func TestOIDMetadata_IsPollable(t *testing.T) {
	tests := []struct {
		name     string
		meta     mib.OIDMetadata
		expected bool
	}{
		{
			name: "pollable scalar",
			meta: mib.OIDMetadata{
				OID: "1.3.6.1.2.1.1.1", Access: "read-only", Status: "current", IsScalar: true,
			},
			expected: true,
		},
		{
			name:     "not accessible",
			meta:     mib.OIDMetadata{Access: "not-accessible", Status: "current", IsScalar: true},
			expected: false,
		},
		{
			name:     "deprecated",
			meta:     mib.OIDMetadata{Access: "read-only", Status: "deprecated", IsScalar: true},
			expected: false,
		},
		{
			name:     "table",
			meta:     mib.OIDMetadata{Access: "read-only", Status: "current", IsTable: true},
			expected: false,
		},
		{
			name:     "table entry",
			meta:     mib.OIDMetadata{Access: "read-only", Status: "current", IsTableEntry: true},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := tt.meta.IsPollable()
			if result != tt.expected {
				t.Errorf("Expected IsPollable() = %v, got %v", tt.expected, result)
			}
		})
	}
}
