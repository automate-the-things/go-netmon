package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jeremyhahn/go-netmon/pkg/client"
)

// A lookup that failed must not read as one that found nothing. The text output
// says "unavailable"; these tests hold --json to the same promise.

// refuse answers every request with status and message.
func refuse(status int, message string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, message, status)
	}
}

// wantErrorField checks that a JSON document carries message under key.
func wantErrorField(t *testing.T, document []byte, key, message string) {
	t.Helper()

	var fields map[string]any
	if err := json.Unmarshal(document, &fields); err != nil {
		t.Fatalf("output is not one JSON document: %v\n%s", err, document)
	}
	if got, _ := fields[key].(string); !strings.Contains(got, message) {
		t.Errorf("%s = %q, want it to carry %q:\n%s", key, got, message, document)
	}
}

func TestProfileShowJSONReportsFailedLookups(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/profiles/1", func(w http.ResponseWriter, _ *http.Request) {
		respondJSON(t, w, testProfile())
	})
	mux.HandleFunc("GET /api/profiles/1/mibs",
		refuse(http.StatusInternalServerError, "mib store unavailable"))
	mux.HandleFunc("GET /api/profiles/1/devices",
		refuse(http.StatusInternalServerError, "device store unavailable"))

	env, out := newFakeEnv(t, mux)
	env.Opts.JSON = true
	if err := runCommand(t, newProfileCommand(env), "show", "1"); err != nil {
		t.Fatalf("profile show --json: %v", err)
	}
	wantErrorField(t, out.Bytes(), "mibs_error", "mib store unavailable")
	wantErrorField(t, out.Bytes(), "devices_error", "device store unavailable")
}

func TestDeviceShowJSONReportsFailedLookups(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/devices/7", func(w http.ResponseWriter, _ *http.Request) {
		respondJSON(t, w, testDeviceFixture())
	})
	mux.HandleFunc("GET /api/devices/7/mibs",
		refuse(http.StatusInternalServerError, "mib store unavailable"))
	mux.HandleFunc("GET /api/devices/7/profiles",
		refuse(http.StatusInternalServerError, "profile store unavailable"))

	env, out := newFakeEnv(t, mux)
	env.Opts.JSON = true
	if err := runCommand(t, newDeviceCommand(env), "show", "7"); err != nil {
		t.Fatalf("device show --json: %v", err)
	}
	wantErrorField(t, out.Bytes(), "mibs_error", "mib store unavailable")
	wantErrorField(t, out.Bytes(), "profiles_error", "profile store unavailable")
}

func TestMonitorDeviceJSONReportsAFailedStatus(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/devices/7", func(w http.ResponseWriter, _ *http.Request) {
		respondJSON(t, w, testDeviceFixture())
	})
	mux.HandleFunc("GET /api/devices/7/status",
		refuse(http.StatusServiceUnavailable, "poller unreachable"))
	mux.HandleFunc("POST /api/metrics/instant", func(w http.ResponseWriter, _ *http.Request) {
		respondJSON(t, w, instantSeries(1))
	})

	env, out := newFakeEnv(t, mux)
	env.Opts.JSON = true
	if err := runCommand(t, newMonitorCommand(env), "7"); err != nil {
		t.Fatalf("monitor --json: %v", err)
	}
	wantErrorField(t, out.Bytes(), "status_error", "poller unreachable")
}

// TestMonitorDeviceRetriesAFailedNameLookup covers a server blip on the first
// frame of a refreshing view: later frames must fetch the names again.
func TestMonitorDeviceRetriesAFailedNameLookup(t *testing.T) {
	for _, failing := range []string{"/api/devices/7/mibs", "/api/mibs/3"} {
		t.Run(failing, func(t *testing.T) {
			mux, _ := namedSeriesMux(t, deviceIFMIBs())
			var failed atomic.Bool
			env, out := newFakeEnv(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == failing && failed.CompareAndSwap(false, true) {
					http.Error(w, "blip", http.StatusServiceUnavailable)
					return
				}
				mux.ServeHTTP(w, r)
			}))

			cmd := newMonitorCommand(env)
			if err := runCommand(t, cmd, "7"); err != nil {
				t.Fatalf("first frame: %v", err)
			}
			if !failed.Load() || strings.Contains(out.String(), "ifInOctets[10]") {
				t.Fatalf("the first lookup did not fail:\n%s", out)
			}

			out.Reset()
			if err := runCommand(t, cmd, "7"); err != nil {
				t.Fatalf("second frame: %v", err)
			}
			if !strings.Contains(out.String(), "ifInOctets[10]") {
				t.Errorf("the second frame still shows raw names:\n%s", out)
			}
		})
	}
}

func TestWalkOfASilentDeviceFailsUnderJSON(t *testing.T) {
	env, out := newFakeEnv(t, walkServer(t, http.StatusGatewayTimeout, client.SNMPWalkResponse{
		Success: false, TimedOut: true, Device: "core-01", Root: "1.3.6.1",
		Error: "device 198.51.100.252 did not answer within 60s",
	}))
	env.Opts.JSON = true

	err := runCommand(t, newDeviceCommand(env), "walk", "core-01")

	var walkErr *WalkError
	if !asWalkError(err, &walkErr) {
		t.Errorf("error is %T (%v), want a *WalkError", err, err)
	}
	// The document is still written, so a script can read the reason.
	wantErrorField(t, out.Bytes(), "error", "did not answer")
}

// TestWalkSendsItsFlagsToTheServer checks that the walk is narrowed where it runs.
func TestWalkSendsItsFlagsToTheServer(t *testing.T) {
	var oid, limit string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/devices/7/walk", func(w http.ResponseWriter, r *http.Request) {
		oid, limit = r.URL.Query().Get("oid"), r.URL.Query().Get("limit")
		respondJSON(t, w, client.SNMPWalkResponse{Success: true, Root: oid})
	})

	env, _ := newFakeEnv(t, mux)
	if err := runCommand(t, newDeviceCommand(env),
		"walk", "7", "--oid", "1.3.6.1.2.1.2.2", "--limit", "2000"); err != nil {
		t.Fatalf("walk: %v", err)
	}
	if oid != "1.3.6.1.2.1.2.2" || limit != "2000" {
		t.Errorf("the server was asked for oid=%q limit=%q", oid, limit)
	}
}
