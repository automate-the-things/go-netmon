package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/webui/storage"
)

// versionBody is a device write with a version of its own.
func versionBody(version string) string {
	return `{"name":"bastion","address":"192.0.2.14","snmp_version":"` + version + `","community":"public"}`
}

// storedVersion returns the version the only stored device has.
func storedVersion(t *testing.T, s *Server) string {
	t.Helper()

	devices, err := s.storage.ListDevices(t.Context())
	if err != nil || len(devices) != 1 {
		t.Fatalf("ListDevices = %v, %v, want one device", devices, err)
	}
	return devices[0].SNMPVersion
}

// TestADeviceWriteStoresTheVersionThePollerReads: create and update drop case and surrounding space.
func TestADeviceWriteStoresTheVersionThePollerReads(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ sent, want string }{
		{strings.ToUpper(pollableVersionV), pollableVersionV}, // V2C, or V3 in a FIPS build
		{" " + pollableVersionV + " ", pollableVersionV},
		{" " + strings.ToUpper(pollableVersion), pollableVersion},
		{" V3 ", "v3"},
	} {
		t.Run("create "+tt.sent, func(t *testing.T) {
			t.Parallel()

			s := newTestServer(t)
			if rec := do(t, s, http.MethodPost, "/api/devices", versionBody(tt.sent)); rec.Code != http.StatusCreated {
				t.Fatalf("status = %d, want 201 (body %q)", rec.Code, rec.Body.String())
			}
			if got := storedVersion(t, s); got != tt.want {
				t.Errorf("stored version = %q, want %q", got, tt.want)
			}
		})
		t.Run("update "+tt.sent, func(t *testing.T) {
			t.Parallel()

			s := newTestServer(t)
			path := "/api/devices/" + itoa(storeDevice(t, s, "bastion", "192.0.2.14"))
			if rec := do(t, s, http.MethodPut, path, versionBody(tt.sent)); rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
			}
			if got := storedVersion(t, s); got != tt.want {
				t.Errorf("stored version = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestADeviceWriteRefusesAnUnknownVersion: the answer is 400 and names the versions allowed; an empty version keeps its own text.
func TestADeviceWriteRefusesAnUnknownVersion(t *testing.T) {
	t.Parallel()

	const allowed = `snmp_version "v4" is not a supported SNMP version; use one of 1, 2c, 3, v1, v2c, v3`
	for _, tt := range []struct{ version, want string }{
		{"v4", allowed},
		{"", "snmp_version is required"},
	} {
		s := newTestServer(t)
		if rec := do(t, s, http.MethodPost, "/api/devices", versionBody(tt.version)); rec.Code != http.StatusBadRequest ||
			strings.TrimSpace(rec.Body.String()) != tt.want {
			t.Errorf("create with %q = %d %q, want 400 %q", tt.version, rec.Code, rec.Body.String(), tt.want)
		}
		if names := storedDeviceNames(t, s); len(names) != 0 {
			t.Errorf("create with %q stored %v", tt.version, names)
		}

		path := "/api/devices/" + itoa(storeDevice(t, s, "bastion", "192.0.2.14"))
		if rec := do(t, s, http.MethodPut, path, versionBody(tt.version)); rec.Code != http.StatusBadRequest ||
			strings.TrimSpace(rec.Body.String()) != tt.want {
			t.Errorf("update with %q = %d %q, want 400 %q", tt.version, rec.Code, rec.Body.String(), tt.want)
		}
		if got := storedVersion(t, s); got != pollableVersionV {
			t.Errorf("update with %q stored version %q, want %q", tt.version, got, pollableVersionV)
		}
	}
}

// TestAStoredVersionIsPushedInTheFormThePollerReads: a record written before the check reaches the poller in the normalised form.
func TestAStoredVersionIsPushedInTheFormThePollerReads(t *testing.T) {
	t.Parallel()

	var id int64
	syncs := append(deviceSyncs[:len(deviceSyncs):len(deviceSyncs)], struct {
		name string
		run  func(context.Context, *Server) error
	}{"assignment", func(ctx context.Context, s *Server) error {
		s.syncDeviceWithPoller(ctx, id, "test")
		return nil
	}})
	for _, sync := range syncs {
		s := newTestServer(t)
		device := pollableDevice("bastion", "192.0.2.14")
		device.SNMPVersion = " " + strings.ToUpper(pollableVersionV)
		if err := s.storage.CreateDevice(t.Context(), device); err != nil {
			t.Fatalf("CreateDevice: %v", err)
		}
		id = device.ID
		pushed := ""
		s.pollerClient = &hookPoller{workerPoller: newWorkerPoller(), onPush: func(_ context.Context, d *storage.Device) {
			pushed = d.SNMPVersion
		}}

		if err := sync.run(t.Context(), s); err != nil {
			t.Fatalf("%s: %v", sync.name, err)
		}
		if pushed != pollableVersionV {
			t.Errorf("%s pushed version %q, want %q", sync.name, pushed, pollableVersionV)
		}
	}
}

// TestThePollerConfigurationCarriesTheVersionThePollerReads: a record written before the check is normalised, and one no poller accepts is sent as stored.
func TestThePollerConfigurationCarriesTheVersionThePollerReads(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ stored, want string }{
		{" " + strings.ToUpper(pollableVersionV), pollableVersionV},
		{"V3 ", "v3"},
		{"V4", "V4"},
	} {
		s := newTestServer(t)
		device := pollableDevice("bastion", "192.0.2.14")
		device.SNMPVersion = tt.stored
		if err := s.storage.CreateDevice(t.Context(), device); err != nil {
			t.Fatalf("CreateDevice: %v", err)
		}

		rec := do(t, s, http.MethodGet, "/api/poller/config", "")
		var answer PollerConfigResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil || len(answer.Devices) != 1 {
			t.Fatalf("answer = %d %q (%v), want one device", rec.Code, rec.Body.String(), err)
		}
		if got := answer.Devices[0].SNMPVersion; got != tt.want {
			t.Errorf("version for %q = %q, want %q", tt.stored, got, tt.want)
		}
	}
}
