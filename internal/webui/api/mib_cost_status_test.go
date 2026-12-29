package api

import (
	"net/http"
	"strings"
	"testing"
)

// The estimate answers 404 for a device or MIB that is not stored and 500 for
// one that cannot be read.
func TestEstimateTellsAMissingRecordFromAFailedRead(t *testing.T) {
	s := damagedStoreServer(t)

	for _, tt := range []struct {
		name, path string
		want       int
		wantBody   string // checked when not empty
	}{
		{"missing device", "/api/devices/9/mibs/2/estimate", http.StatusNotFound, "device 9 not found"},
		{"missing MIB", "/api/devices/2/mibs/9/estimate", http.StatusNotFound, "MIB 9 not found"},
		{"unreadable device", "/api/devices/1/mibs/2/estimate", http.StatusInternalServerError, ""},
		{"unreadable MIB", "/api/devices/2/mibs/1/estimate", http.StatusInternalServerError, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, s, http.MethodGet, tt.path, "")
			if rec.Code != tt.want {
				t.Errorf("status = %d %q, want %d", rec.Code, rec.Body, tt.want)
			}
			if got := strings.TrimSpace(rec.Body.String()); tt.wantBody != "" && got != tt.wantBody {
				t.Errorf("body = %q, want %q", got, tt.wantBody)
			}
		})
	}
}
