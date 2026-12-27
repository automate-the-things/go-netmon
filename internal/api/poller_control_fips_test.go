//go:build fips

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A refused request changes nothing. An update removes the held device before it
// adds the new one, so the refusal has to come before the removal.
func TestFIPSControlAPIRefusesV2c(t *testing.T) {
	t.Parallel()

	handler := newTestHandler(t)
	held := pollableDevice("held", deadAddress(t))
	if err := handler.poller.AddDevice(t.Context(), held); err != nil {
		t.Fatalf("AddDevice: %v", err)
	}

	v2c := func(name string) RegisterDeviceRequest {
		return RegisterDeviceRequest{
			Name: name, Address: deadAddress(t), SNMPVersion: "2c", Community: "public",
			PollInterval: 60, Enabled: true,
		}
	}
	check := func(t *testing.T, w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != http.StatusBadRequest {
			t.Errorf("status = %d, want %d: %s", w.Code, http.StatusBadRequest, w.Body)
		}
		if !strings.Contains(w.Body.String(), "snmp_version") {
			t.Errorf("the answer does not name snmp_version: %s", w.Body)
		}

		list := httptest.NewRecorder()
		handler.HandleListDevices(list, request(t, http.MethodGet, "/api/poller/devices", nil))
		var polled ListDevicesResponse
		if err := json.NewDecoder(list.Body).Decode(&polled); err != nil {
			t.Fatalf("decoding the device list: %v", err)
		}
		if len(polled.Devices) != 1 || polled.Devices[0].Name != held.Name ||
			polled.Devices[0].SNMPVersion != held.SNMPVersion {
			t.Errorf("the poller holds %+v, want only the device %q as it was", polled.Devices, held.Name)
		}
	}

	t.Run("register", func(t *testing.T) {
		w := httptest.NewRecorder()
		handler.HandleRegisterDevice(w, request(t, http.MethodPost, "/api/poller/devices", v2c("new")))
		check(t, w)
	})
	t.Run("update", func(t *testing.T) {
		w := httptest.NewRecorder()
		handler.HandleUpdateDevice(w, request(t, http.MethodPut, "/api/poller/devices/held", v2c("held")))
		check(t, w)
	})
}
