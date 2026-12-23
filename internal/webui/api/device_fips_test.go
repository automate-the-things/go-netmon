//go:build fips

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cockroachdb/pebble"
	"github.com/gorilla/mux"

	"github.com/jeremyhahn/go-netmon/internal/testsupport"
	"github.com/jeremyhahn/go-netmon/internal/webui/storage"
	ws "github.com/jeremyhahn/go-netmon/internal/webui/websocket"
)

// serve sends one request through the server's router.
func serve(t *testing.T, s *Server, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()

	rec := httptest.NewRecorder()
	s.router.ServeHTTP(rec, httptest.NewRequest(method, target, strings.NewReader(body)))
	return rec
}

func TestFIPSDeviceWriteIsRefused(t *testing.T) {
	t.Parallel()

	s := newTestServer(t)
	id := storeDevice(t, s, "held", "192.0.2.1")
	before := serve(t, s, http.MethodGet, "/api/devices", "").Body.String()

	settings := []struct{ field, body string }{
		{"snmp_version", `"snmp_version":"v1","community":"public"`},
		{"snmp_version", `"snmp_version":"v2c","community":"public"`},
		{"auth_protocol", `"snmp_version":"v3","username":"u","auth_protocol":"MD5","auth_password":"passphrase"`},
		{"auth_protocol", `"snmp_version":"v3","username":"u","auth_protocol":"SHA","auth_password":"passphrase"`},
		{"priv_protocol", `"snmp_version":"v3","username":"u","auth_protocol":"SHA256","auth_password":"passphrase",` +
			`"priv_protocol":"DES","priv_password":"passphrase"`},
	}
	writes := []struct{ method, target string }{
		{http.MethodPost, "/api/devices"},
		{http.MethodPut, "/api/devices/" + itoa(id)},
	}
	for _, write := range writes {
		for _, setting := range settings {
			t.Run(write.method+" "+setting.body, func(t *testing.T) {
				rec := serve(t, s, write.method, write.target,
					`{"name":"changed","address":"192.0.2.2",`+setting.body+`}`)
				if rec.Code != http.StatusBadRequest {
					t.Errorf("status = %d, want %d: %s", rec.Code, http.StatusBadRequest, rec.Body)
				}
				if !strings.Contains(rec.Body.String(), setting.field) {
					t.Errorf("the answer does not name %s: %s", setting.field, rec.Body)
				}
				if after := serve(t, s, http.MethodGet, "/api/devices", "").Body.String(); after != before {
					t.Errorf("the stored devices changed from %s to %s", before, after)
				}
			})
		}
	}
}

// refusedDeviceServer returns a server whose store already holds a device this
// build refuses, as an ordinary build would have written it.
func refusedDeviceServer(t *testing.T, device *storage.Device) *Server {
	t.Helper()

	path := filepath.Join(t.TempDir(), "webui.db")
	record, err := json.Marshal(device)
	if err != nil {
		t.Fatalf("encoding the device: %v", err)
	}
	db, err := pebble.Open(path, &pebble.Options{})
	if err != nil {
		t.Fatalf("pebble.Open: %v", err)
	}
	key := fmt.Sprintf("%s%020d", storage.PrefixDevice, device.ID)
	if setErr := db.Set([]byte(key), record, pebble.Sync); setErr != nil {
		t.Fatalf("storing the device: %v", setErr)
	}
	if closeErr := db.Close(); closeErr != nil {
		t.Fatalf("closing the store: %v", closeErr)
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

func TestFIPSProbeSendsNothing(t *testing.T) {
	t.Parallel()

	agent, err := testsupport.NewSNMPAgent(testsupport.OctetString("1.3.6.1.2.1.1.1.0", "agent"))
	if err != nil {
		t.Fatalf("NewSNMPAgent: %v", err)
	}
	t.Cleanup(func() { _ = agent.Close() })

	refused := func(t *testing.T, s *Server, method, target, body string) {
		t.Helper()

		rec := serve(t, s, method, target, body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want %d: %s", rec.Code, http.StatusBadRequest, rec.Body)
		}
		var answer struct {
			Rejected bool   `json:"rejected"`
			Error    string `json:"error"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
			t.Fatalf("decoding %q: %v", rec.Body, err)
		}
		if !answer.Rejected || !strings.Contains(answer.Error, "snmp_version") {
			t.Errorf("answer = %+v, want a rejection that names snmp_version", answer)
		}
		if got := agent.Requests(); got != 0 {
			t.Errorf("the agent received %d requests, want none", got)
		}
	}

	for _, version := range []string{"v1", "v2c"} {
		s := refusedDeviceServer(t, &storage.Device{
			ID: 7, Name: "old", Address: agent.Addr(), SNMPVersion: version, Community: "public",
		})
		adHoc := fmt.Sprintf(`{"address":%q,"snmp_version":%q,"community":"public"}`, agent.Addr(), version)

		t.Run(version+" stored test", func(t *testing.T) {
			refused(t, s, http.MethodPost, "/api/devices/7/test-snmp", "")
		})
		t.Run(version+" stored walk", func(t *testing.T) {
			refused(t, s, http.MethodGet, "/api/devices/7/walk", "")
		})
		t.Run(version+" ad hoc test", func(t *testing.T) {
			refused(t, s, http.MethodPost, "/api/snmp/test", adHoc)
		})
		t.Run(version+" ad hoc walk", func(t *testing.T) {
			refused(t, s, http.MethodPost, "/api/snmp/walk", adHoc)
		})
	}

	// A test without a version means v2c.
	t.Run("ad hoc test without a version", func(t *testing.T) {
		refused(t, newTestServer(t), http.MethodPost, "/api/snmp/test",
			fmt.Sprintf(`{"address":%q,"community":"public"}`, agent.Addr()))
	})
}
