package api

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cockroachdb/pebble"
	"github.com/gorilla/mux"

	mibstorage "github.com/jeremyhahn/go-netmon/internal/mib/storage"
	"github.com/jeremyhahn/go-netmon/internal/webui/storage"
	ws "github.com/jeremyhahn/go-netmon/internal/webui/websocket"
)

// damagedStoreServer serves a store in which record 1 of each kind cannot be
// read, record 2 can, and no other is stored. The read failure quotes "not
// found", so a handler that matches the text takes it for a missing record.
func damagedStoreServer(t *testing.T) *Server {
	t.Helper()
	path := filepath.Join(t.TempDir(), "webui.db")
	db, err := pebble.Open(path, &pebble.Options{})
	if err != nil {
		t.Fatalf("pebble.Open: %v", err)
	}
	const damaged = `{"created_at":"not found","imported_at":"not found"}`
	id := func(n int) string { return fmt.Sprintf("%020d", n) }
	for key, value := range map[string]string{
		storage.PrefixDevice + id(1):                  damaged,
		storage.PrefixMIB + id(1):                     damaged,
		storage.PrefixProfile + id(1):                 damaged,
		storage.PrefixNameIndex + "device:damaged":    id(1),
		storage.PrefixDevice + id(2):                  `{"id":2,"name":"sw2","address":"192.0.2.2"}`,
		storage.PrefixMIB + id(2):                     `{"id":2,"name":"OK-MIB"}`,
		storage.PrefixProfile + id(2):                 `{"id":2,"name":"core"}`,
		storage.PrefixNameIndex + "device:sw2":        id(2),
		storage.PrefixNameIndex + "mib:OK-MIB":        id(2),
		storage.PrefixNameIndex + "profile:" + "core": id(2),
	} {
		if setErr := db.Set([]byte(key), []byte(value), pebble.Sync); setErr != nil {
			t.Fatalf("store %s: %v", key, setErr)
		}
	}
	if closeErr := db.Close(); closeErr != nil {
		t.Fatalf("close the store: %v", closeErr)
	}

	store, err := storage.New(path)
	if err != nil {
		t.Fatalf("storage.New: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	s := &Server{router: mux.NewRouter(), storage: store, hub: ws.NewHub(nil, nil)}
	s.routes()
	return s
}

// A read answers 404 for a record that is not stored and 500 for one that
// cannot be read.
func TestReadsTellAMissingRecordFromAFailedRead(t *testing.T) {
	s := damagedStoreServer(t)

	for _, tt := range []struct {
		name, method    string
		missing, failed string // paths
		missingBody     string // request bodies
		failedBody      string
		wantMissing     string // the 404 text
	}{
		{name: "profile", missing: "/api/profiles/9", failed: "/api/profiles/1",
			wantMissing: "device profile not found"},
		{name: "device", missing: "/api/devices/9", failed: "/api/devices/1",
			wantMissing: "device not found"},
		{name: "MIB", missing: "/api/mibs/9", failed: "/api/mibs/1", wantMissing: "MIB not found"},
		{name: "MIB tables", missing: "/api/mibs/9/tables", failed: "/api/mibs/1/tables",
			wantMissing: "MIB not found"},
		{name: "MIB of a MIB dashboard", missing: "/api/mibs/9/dashboard?device=sw2",
			failed: "/api/mibs/1/dashboard?device=sw2", wantMissing: "MIB not found"},
		{name: "device of a MIB dashboard", missing: "/api/mibs/2/dashboard?device=ghost",
			failed: "/api/mibs/2/dashboard?device=damaged", wantMissing: "device not found"},
		{name: "device of an object plan", missing: "/api/devices/9/mibs/2/objects",
			failed: "/api/devices/1/mibs/2/objects", wantMissing: "device 9 not found"},
		{name: "MIB of an object plan", missing: "/api/devices/2/mibs/9/objects",
			failed: "/api/devices/2/mibs/1/objects", wantMissing: "MIB 9 not found"},
		{name: "device of a device dashboard", missing: "/api/devices/9/dashboard",
			failed: "/api/devices/1/dashboard", wantMissing: "device not found"},
		{name: "device of a generated dashboard", method: http.MethodPost,
			missing: "/api/dashboards/generate", failed: "/api/dashboards/generate",
			missingBody: `{"device_id":9,"mib_ids":[2]}`, failedBody: `{"device_id":1,"mib_ids":[2]}`,
			wantMissing: "device not found"},
		{name: "MIB of a generated dashboard", method: http.MethodPost,
			missing: "/api/dashboards/generate", failed: "/api/dashboards/generate",
			missingBody: `{"device_id":2,"mib_ids":[9]}`, failedBody: `{"device_id":2,"mib_ids":[1]}`,
			wantMissing: "MIB 9 not found"},
		{name: "device of a status", missing: "/api/devices/9/status", failed: "/api/devices/1/status",
			wantMissing: "device not found"},
		{name: "device of an SNMP test", method: http.MethodPost,
			missing: "/api/devices/9/test-snmp", failed: "/api/devices/1/test-snmp",
			wantMissing: "device not found"},
		{name: "device of a walk", missing: "/api/devices/9/walk", failed: "/api/devices/1/walk",
			wantMissing: "device not found"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			method := tt.method
			if method == "" {
				method = http.MethodGet
			}
			rec := do(t, s, method, tt.missing, tt.missingBody)
			if rec.Code != http.StatusNotFound || strings.TrimSpace(rec.Body.String()) != tt.wantMissing {
				t.Errorf("a missing record: %d %q, want 404 %q", rec.Code, rec.Body, tt.wantMissing)
			}
			if rec = do(t, s, method, tt.failed, tt.failedBody); rec.Code != http.StatusInternalServerError {
				t.Errorf("a failed read: %d %q, want 500", rec.Code, rec.Body)
			}
		})
	}
}

// The module lookup by name answers 404 only for a module the store does not
// hold.
func TestModuleLookupTellsAMissingModuleFromAFailedRead(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		want int
	}{
		{"missing", fmt.Errorf("module not found: %w", &mibstorage.ModuleNotFoundError{Module: "X-MIB"}), 404},
		{"failed read", errors.New("failed to list OIDs: disk full"), 500},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newTestServer(t)
			s.mibProvider = &stubMIBProvider{err: tt.err}
			rec := do(t, s, http.MethodGet, "/api/mibs/X-MIB", "")
			if rec.Code != tt.want || strings.TrimSpace(rec.Body.String()) != tt.err.Error() {
				t.Errorf("answer = %d %q, want %d %q", rec.Code, rec.Body, tt.want, tt.err)
			}
		})
	}
}
