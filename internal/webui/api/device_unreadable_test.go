package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cockroachdb/pebble"
	"github.com/gorilla/mux"

	"github.com/jeremyhahn/go-netmon/internal/webui/storage"
	ws "github.com/jeremyhahn/go-netmon/internal/webui/websocket"
)

// A device record that cannot be read is a server fault. Only an absent one is
// answered as "not found".
func TestUnreadableDeviceIsAServerError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "webui.db")
	db, err := pebble.Open(path, &pebble.Options{})
	if err != nil {
		t.Fatalf("pebble.Open: %v", err)
	}
	key := fmt.Sprintf("%s%020d", storage.PrefixDevice, 1)
	if setErr := db.Set([]byte(key), []byte("{"), pebble.Sync); setErr != nil {
		t.Fatalf("store the damaged record: %v", setErr)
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

	update, err := json.Marshal(pollableDevice("bastion", "192.0.2.14"))
	if err != nil {
		t.Fatalf("encode the update: %v", err)
	}

	for method, body := range map[string]string{
		http.MethodGet:    "",
		http.MethodPut:    string(update),
		http.MethodDelete: "",
	} {
		t.Run(method, func(t *testing.T) {
			rec := do(t, s, method, "/api/devices/1", body)
			if rec.Code != http.StatusInternalServerError {
				t.Errorf("status = %d, want 500 (body %q)", rec.Code, rec.Body)
			}
			if !strings.HasPrefix(rec.Body.String(), "failed to get device: ") {
				t.Errorf("body = %q, want the read failure", rec.Body)
			}
		})
	}

	if rec := do(t, s, http.MethodGet, "/api/devices/2", ""); rec.Code != http.StatusNotFound {
		t.Errorf("an absent device: status = %d, want 404", rec.Code)
	}
}
