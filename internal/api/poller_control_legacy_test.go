//go:build !fips

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// SNMPv1 and v2c devices can be registered only in the ordinary build.
func TestRegisterCommunityVersions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		version    string
		community  string
		wantStatus int
	}{
		{"v1", "1", "public", http.StatusCreated},
		{"v2c", "2c", "public", http.StatusCreated},
		{"v1 without a community", "1", "", http.StatusBadRequest},
		{"v2c without a community", "2c", "", http.StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := newTestHandler(t)
			body := RegisterDeviceRequest{
				Name: "bastion", Address: deadAddress(t), SNMPVersion: tt.version, Community: tt.community,
				PollInterval: 60, Enabled: true,
			}

			w := httptest.NewRecorder()
			handler.HandleRegisterDevice(w, request(t, http.MethodPost, "/api/poller/devices", body))
			if w.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d: %s", w.Code, tt.wantStatus, w.Body)
			}

			err := handler.validateRegisterRequest(&body)
			if (err == nil) != (tt.wantStatus == http.StatusCreated) {
				t.Errorf("validateRegisterRequest = %v", err)
			}
		})
	}
}
