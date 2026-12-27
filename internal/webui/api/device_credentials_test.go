package api

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/snmppolicy"
	"github.com/jeremyhahn/go-netmon/internal/webui/storage"
)

// The secrets of these tests. Each is unlike any other text of a response.
const (
	secretCommunity = "zq-community-secret"
	secretAuth      = "zq-auth-passphrase"
	secretPriv      = "zq-priv-passphrase"
)

// devicePoller is a poller client that keeps the device records it is sent.
type devicePoller struct {
	recordingPoller
	devices []storage.Device
}

func (p *devicePoller) RegisterDevice(
	_ context.Context, d *storage.Device, _ []string, _ map[string]config.ModuleFilter,
) error {
	p.devices = append(p.devices, *d)
	return nil
}

func (p *devicePoller) UpdateDevice(
	_ context.Context, d *storage.Device, _ []string, _ map[string]config.ModuleFilter,
) error {
	p.devices = append(p.devices, *d)
	return nil
}

// last returns the credentials of the last record the poller was sent.
func (p *devicePoller) last(t *testing.T) credentials {
	t.Helper()

	if len(p.devices) == 0 {
		t.Fatal("the poller was sent no device")
	}
	return credentialsOf(&p.devices[len(p.devices)-1])
}

type credentials struct{ community, auth, priv string }

func credentialsOf(d *storage.Device) credentials {
	return credentials{d.Community, d.AuthPassword, d.PrivPassword}
}

// credentialServer is a server built by NewServer over a store of its own.
func credentialServer(t *testing.T) (*Server, *devicePoller) {
	t.Helper()

	poller := &devicePoller{}
	s, err := NewServer(Config{
		DBPath:       filepath.Join(t.TempDir(), "webui.db"),
		PollerClient: poller,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = s.storage.Close() })
	return s, poller
}

// body is a device write request.
type body map[string]any

// with returns a copy of b with the given fields set, or removed when nil.
func (b body) with(fields body) body {
	out := maps.Clone(b)
	for name, value := range fields {
		if value == nil {
			delete(out, name)
			continue
		}
		out[name] = value
	}
	return out
}

func v3Body() body {
	return body{
		"name": "core-01", "address": "192.0.2.1", "port": 161, "snmp_version": "v3",
		"username": "monitor", "auth_protocol": "SHA256", "priv_protocol": "AES",
		"auth_password": secretAuth, "priv_password": secretPriv,
	}
}

func v2cBody() body {
	return body{
		"name": "core-01", "address": "192.0.2.1", "port": 161, "snmp_version": "v2c",
		"community": secretCommunity,
	}
}

// credentialCase is a device of one SNMP version and the secrets it holds.
type credentialCase struct {
	name   string
	body   body
	stored credentials
}

// credentialCases are the devices this build accepts: a FIPS build has no v2c.
func credentialCases() []credentialCase {
	cases := []credentialCase{{"v3", v3Body(), credentials{auth: secretAuth, priv: secretPriv}}}
	if snmppolicy.Check("v2c", "", "") == nil {
		cases = append(cases, credentialCase{"v2c", v2cBody(), credentials{community: secretCommunity}})
	}
	return cases
}

// withoutCredentials is b as an operator sends it who changes something else.
func (b body) withoutCredentials() body {
	return b.with(body{"community": nil, "auth_password": nil, "priv_password": nil})
}

// createDevice stores a device through the API and returns its path.
func createDevice(t *testing.T, s *Server, b body) string {
	t.Helper()

	rec := doRequest(t, s, http.MethodPost, "/api/devices", b)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d: %s", rec.Code, rec.Body)
	}
	var created struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decoding %s: %v", rec.Body, err)
	}
	return "/api/devices/" + itoa(created.ID)
}

// updateDevice sends an update that must be accepted.
func updateDevice(t *testing.T, s *Server, path string, b body) {
	t.Helper()

	if rec := doRequest(t, s, http.MethodPut, path, b); rec.Code != http.StatusOK {
		t.Fatalf("update = %d: %s", rec.Code, rec.Body)
	}
}

// onlyDevice returns the one record the store holds.
func onlyDevice(t *testing.T, s *Server) storage.Device {
	t.Helper()

	devices, err := s.storage.ListDevices(t.Context())
	if err != nil {
		t.Fatalf("ListDevices: %v", err)
	}
	if len(devices) != 1 {
		t.Fatalf("the store holds %d devices, want 1", len(devices))
	}
	return devices[0]
}

func TestDeviceResponsesCarryNoCredential(t *testing.T) {
	t.Parallel()

	for _, tt := range credentialCases() {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s, _ := credentialServer(t)
			check := func(what string, raw []byte) {
				t.Helper()

				for _, secret := range []string{secretCommunity, secretAuth, secretPriv} {
					if strings.Contains(string(raw), secret) {
						t.Errorf("%s returns the secret %q: %s", what, secret, raw)
					}
				}
				var view map[string]any
				if err := json.Unmarshal(raw, &view); err != nil {
					t.Fatalf("%s: decoding %s: %v", what, raw, err)
				}
				for _, field := range []string{"community", "auth_password", "priv_password"} {
					if _, present := view[field]; present {
						t.Errorf("%s carries %q: %s", what, field, raw)
					}
				}
				want := map[string]bool{
					"community_set":     tt.stored.community != "",
					"auth_password_set": tt.stored.auth != "",
					"priv_password_set": tt.stored.priv != "",
				}
				for field, set := range want {
					if got, stated := view[field].(bool); !stated || got != set {
						t.Errorf("%s: %s = %v, want %v", what, field, view[field], set)
					}
				}
			}

			rec := doRequest(t, s, http.MethodPost, "/api/devices", tt.body)
			if rec.Code != http.StatusCreated {
				t.Fatalf("create = %d: %s", rec.Code, rec.Body)
			}
			check("POST", rec.Body.Bytes())

			path := "/api/devices/" + itoa(onlyDevice(t, s).ID)
			rec = doRequest(t, s, http.MethodPut, path, tt.body)
			if rec.Code != http.StatusOK {
				t.Fatalf("update = %d: %s", rec.Code, rec.Body)
			}
			check("PUT", rec.Body.Bytes())
			check("GET one", doRequest(t, s, http.MethodGet, path, nil).Body.Bytes())

			var list struct {
				Devices []json.RawMessage `json:"devices"`
			}
			rec = doRequest(t, s, http.MethodGet, "/api/devices", nil)
			if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
				t.Fatalf("decoding the list: %v", err)
			}
			if len(list.Devices) != 1 {
				t.Fatalf("listed %d devices, want 1", len(list.Devices))
			}
			check("GET list", list.Devices[0])
		})
	}
}

func TestUpdateWithoutCredentialsKeepsTheStoredOnes(t *testing.T) {
	t.Parallel()

	omissions := map[string]func(body) body{
		"absent": body.withoutCredentials,
		"empty": func(b body) body {
			return b.with(body{"community": "", "auth_password": "", "priv_password": ""})
		},
	}
	for _, tt := range credentialCases() {
		for how, omit := range omissions {
			t.Run(tt.name+" "+how, func(t *testing.T) {
				t.Parallel()

				s, poller := credentialServer(t)
				path := createDevice(t, s, tt.body)
				updateDevice(t, s, path, omit(tt.body).with(body{"name": "renamed", "poll_interval": 120}))

				stored := onlyDevice(t, s)
				if stored.Name != "renamed" || storage.PollIntervalOf(&stored) != 120 {
					t.Errorf("the update was not stored: %q polled every %d s",
						stored.Name, storage.PollIntervalOf(&stored))
				}
				if got := credentialsOf(&stored); got != tt.stored {
					t.Errorf("stored credentials = %+v, want %+v", got, tt.stored)
				}
				if got := poller.last(t); got != tt.stored {
					t.Errorf("the poller was sent %+v, want %+v", got, tt.stored)
				}
			})
		}
	}
}

func TestUpdateReplacesACredentialItCarries(t *testing.T) {
	t.Parallel()

	const replacement = "zq-replacement-secret"
	fields := map[string]struct {
		field string
		want  func(credentials) credentials
	}{
		"v2c community": {"community", func(c credentials) credentials { c.community = replacement; return c }},
		"v3 auth":       {"auth_password", func(c credentials) credentials { c.auth = replacement; return c }},
		"v3 priv":       {"priv_password", func(c credentials) credentials { c.priv = replacement; return c }},
	}
	for _, tt := range credentialCases() {
		for name, replace := range fields {
			if !strings.HasPrefix(name, tt.name+" ") {
				continue
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()

				s, poller := credentialServer(t)
				path := createDevice(t, s, tt.body)
				updateDevice(t, s, path, tt.body.withoutCredentials().with(body{replace.field: replacement}))

				want := replace.want(tt.stored)
				stored := onlyDevice(t, s)
				if got := credentialsOf(&stored); got != want {
					t.Errorf("stored credentials = %+v, want %+v", got, want)
				}
				if got := poller.last(t); got != want {
					t.Errorf("the poller was sent %+v, want %+v", got, want)
				}
			})
		}
	}
}

func TestUpdateDropsCredentialsTheVersionDoesNotUse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		before body
		change body
		want   credentials
	}{
		{"no privacy", v3Body(), body{"priv_protocol": ""}, credentials{auth: secretAuth}},
		{"no authentication", v3Body(), body{"auth_protocol": "", "priv_protocol": ""}, credentials{}},
		{"protocols named none", v3Body(), body{"auth_protocol": "none", "priv_protocol": "NONE"}, credentials{}},
		{
			"another authentication protocol", v3Body(), body{"auth_protocol": "SHA512"},
			credentials{auth: secretAuth, priv: secretPriv},
		},
		{
			"v3 to v2c", v3Body(), body{"snmp_version": "v2c", "community": secretCommunity},
			credentials{community: secretCommunity},
		},
		{
			"v2c to v3", v2cBody(), body{
				"snmp_version": "v3", "username": "monitor", "auth_protocol": "SHA256", "auth_password": secretAuth,
			},
			credentials{auth: secretAuth},
		},
		{"v2c to v1", v2cBody(), body{"snmp_version": "v1"}, credentials{community: secretCommunity}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			after := tt.before.withoutCredentials().with(tt.change)
			for _, version := range []any{tt.before["snmp_version"], after["snmp_version"]} {
				if err := snmppolicy.Check(version.(string), "", ""); err != nil {
					t.Skipf("this build has no such device: %v", err)
				}
			}

			s, poller := credentialServer(t)
			path := createDevice(t, s, tt.before)
			updateDevice(t, s, path, after)

			stored := onlyDevice(t, s)
			if got := credentialsOf(&stored); got != tt.want {
				t.Errorf("stored credentials = %+v, want %+v", got, tt.want)
			}
			if got := poller.last(t); got != tt.want {
				t.Errorf("the poller was sent %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestUpdateThatChangesAddressOrPortRequiresTheCredentials(t *testing.T) {
	t.Parallel()

	moves := map[string]body{
		"address":         {"address": "192.0.2.66"},
		"port":            {"port": 1161},
		"port in address": {"address": "192.0.2.1:1161"},
	}
	for _, tt := range credentialCases() {
		for what, move := range moves {
			t.Run(tt.name+" "+what, func(t *testing.T) {
				t.Parallel()

				s, poller := credentialServer(t)
				path := createDevice(t, s, tt.body)
				before, sent := onlyDevice(t, s), len(poller.devices)

				refuse := func(b body, missing ...string) {
					t.Helper()

					rec := doRequest(t, s, http.MethodPut, path, b)
					if rec.Code != http.StatusBadRequest {
						t.Errorf("update = %d, want 400: %s", rec.Code, rec.Body)
					}
					for _, field := range missing {
						if !strings.Contains(rec.Body.String(), field) {
							t.Errorf("the answer does not name %s: %s", field, rec.Body)
						}
					}
					if got := onlyDevice(t, s); got.Address != before.Address || got.Port != before.Port ||
						credentialsOf(&got) != credentialsOf(&before) {
						t.Errorf("a refused update changed the store: %+v", got)
					}
					if len(poller.devices) != sent {
						t.Error("a refused update reached the poller")
					}
				}

				moved := tt.body.with(move)
				var used []string
				for _, field := range []string{"community", "auth_password", "priv_password"} {
					if _, uses := tt.body[field]; !uses {
						continue
					}
					used = append(used, field)
					refuse(moved.with(body{field: nil}), field)
					refuse(moved.with(body{field: ""}), field)
				}
				refuse(moved.withoutCredentials(), used...)

				updateDevice(t, s, path, moved)
				if got := onlyDevice(t, s); got.Address == before.Address && got.Port == before.Port {
					t.Error("an update with every credential did not move the device")
				}
			})
		}
	}

	t.Run("an omitted port is the default one", func(t *testing.T) {
		t.Parallel()

		s, _ := credentialServer(t)
		path := createDevice(t, s, v3Body())
		updateDevice(t, s, path, v3Body().withoutCredentials().with(body{"port": nil}))
		if got := onlyDevice(t, s).Port; got != storage.DefaultDevicePort {
			t.Errorf("port = %d, want %d", got, storage.DefaultDevicePort)
		}

		path = createDevice(t, s, v3Body().with(body{"name": "core-02", "port": 1161}))
		rec := doRequest(t, s, http.MethodPut, path,
			v3Body().withoutCredentials().with(body{"name": "core-02", "port": nil}))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("omitting a port other than the default = %d, want 400: %s", rec.Code, rec.Body)
		}
	})
}
