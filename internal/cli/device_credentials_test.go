package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/jeremyhahn/go-netmon/pkg/client"
)

func TestDeviceShowPrintsWhetherCredentialsAreSet(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, record string
		want         map[string]string
	}{
		{
			"v2c",
			`{"id":7,"name":"core-01","snmp_version":"2c","community_set":true}`,
			map[string]string{"Community": "set", "Auth password": "not set", "Privacy password": "not set"},
		},
		{
			"v3",
			`{"id":7,"name":"core-01","snmp_version":"3","auth_password_set":true,"priv_password_set":true}`,
			map[string]string{"Community": "not set", "Auth password": "set", "Privacy password": "set"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/devices", deviceListHandler(t, client.Device{ID: 7, Name: "core-01"}))
			mux.HandleFunc("GET /api/devices/7", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tt.record))
			})

			env, out := newFakeEnv(t, mux)
			if err := runCommand(t, newDeviceCommand(env), "show", "core-01"); err != nil {
				t.Fatalf("device show: %v", err)
			}

			printed := map[string]string{}
			for line := range strings.Lines(out.String()) {
				if label, value, found := strings.Cut(line, ":"); found {
					printed[strings.TrimSpace(label)] = strings.TrimSpace(value)
				}
			}
			for label, want := range tt.want {
				if printed[label] != want {
					t.Errorf("%s = %q, want %q in:\n%s", label, printed[label], want, out)
				}
			}
		})
	}
}

// TestDeviceUpdateSendsOnlyTheCredentialsItNames reads a device from a server
// that still returns credentials: none of them may travel back.
func TestDeviceUpdateSendsOnlyTheCredentialsItNames(t *testing.T) {
	const record = `{"id":7,"name":"core-01","address":"192.0.2.1","port":161,"snmp_version":"3",
		"username":"monitor","auth_protocol":"SHA256","priv_protocol":"AES",
		"community":"stored","auth_password":"stored","priv_password":"stored"}`

	tests := []struct {
		name string
		env  map[string]string
		args []string
		want map[string]string
	}{
		{"none", nil, []string{"--name", "core-02"}, nil},
		{"community", nil, []string{"--community", "new"}, map[string]string{"community": "new"}},
		{"auth password", nil, []string{"--auth-password", "new"}, map[string]string{"auth_password": "new"}},
		{"priv password", nil, []string{"--priv-password", "new"}, map[string]string{"priv_password": "new"}},
		{
			"passwords of the environment",
			map[string]string{"NETMON_AUTH_PASSWORD": "auth", "NETMON_PRIV_PASSWORD": "priv"},
			[]string{"--name", "core-02"},
			map[string]string{"auth_password": "auth", "priv_password": "priv"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("NETMON_AUTH_PASSWORD", tt.env["NETMON_AUTH_PASSWORD"])
			t.Setenv("NETMON_PRIV_PASSWORD", tt.env["NETMON_PRIV_PASSWORD"])

			var sent map[string]any
			mux := http.NewServeMux()
			mux.HandleFunc("GET /api/devices", deviceListHandler(t, client.Device{ID: 7, Name: "core-01"}))
			mux.HandleFunc("GET /api/devices/7", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(record))
			})
			mux.HandleFunc("PUT /api/devices/7", func(w http.ResponseWriter, r *http.Request) {
				if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
					t.Errorf("decoding the request: %v", err)
				}
				_, _ = w.Write([]byte(record))
			})

			env, _ := newFakeEnv(t, mux)
			if err := runCommand(t, newDeviceCommand(env), append([]string{"update", "core-01"}, tt.args...)...); err != nil {
				t.Fatalf("device update: %v", err)
			}
			if sent["username"] != "monitor" {
				t.Errorf("username = %v, want the stored one", sent["username"])
			}
			for _, field := range []string{"community", "auth_password", "priv_password"} {
				value, present := sent[field]
				want, named := tt.want[field]
				if present != named || (named && value != want) {
					t.Errorf("%s sent = %v (%v), want %v (%q)", field, present, value, named, want)
				}
			}
		})
	}
}
