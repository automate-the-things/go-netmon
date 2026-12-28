package api

import (
	"net/http"
	"strings"
	"testing"
)

// A write to a record or an assignment that is not stored answers 404, and one
// whose record cannot be read answers 500.
func TestWritesTellAMissingRecordFromAFailedRead(t *testing.T) {
	s := damagedStoreServer(t)
	device := `{"name":"x","address":"192.0.2.4","snmp_version":"` + pollableVersionV + `"}`

	for _, tt := range []struct {
		name, method, path, body string
		want                     int
		text                     string
	}{
		{"update a device", http.MethodPut, "/api/devices/9", device, 404, "device not found"},
		{"delete a device", http.MethodDelete, "/api/devices/9", "", 404, "device not found"},
		{"update a profile", http.MethodPut, "/api/profiles/9", `{"name":"x"}`, 404, "device profile not found"},
		{"delete a profile", http.MethodDelete, "/api/profiles/9", "", 404, "device profile not found"},
		{"delete a MIB", http.MethodDelete, "/api/mibs/9", "", 404, "MIB not found"},
		{"tag a MIB", http.MethodPut, "/api/mibs/9/tags", `{"tags":["x"]}`, 404,
			"failed to update MIB tags: MIB not found"},
		{"assign to an unknown device", http.MethodPost, "/api/devices/9/mibs", `{"mib_id":2}`, 404, "device not found"},
		{"assign an unknown MIB", http.MethodPost, "/api/devices/2/mibs", `{"mib_id":9}`, 404, "MIB not found"},
		{"remove an unassigned MIB", http.MethodDelete, "/api/devices/2/mibs/2", "", 404, "MIB not assigned to device"},
		{"give a profile to an unknown device", http.MethodPost, "/api/devices/9/profiles/2", "", 404, "device not found"},
		{"give an unknown profile", http.MethodPost, "/api/devices/2/profiles/9", "", 404, "profile not found"},
		{"remove an unassigned profile", http.MethodDelete, "/api/devices/2/profiles/2", "", 404,
			"profile not assigned to device"},
		{"assign to an unknown profile", http.MethodPost, "/api/profiles/9/mibs", `{"mib_id":2}`, 404, "profile not found"},
		{"assign an unknown MIB to a profile", http.MethodPost, "/api/profiles/2/mibs", `{"mib_id":9}`, 404, "MIB not found"},
		{"remove a MIB a profile lacks", http.MethodDelete, "/api/profiles/2/mibs/2", "", 404,
			"MIB not assigned to profile"},

		{"update an unreadable device", http.MethodPut, "/api/devices/1", device, 500, ""},
		{"delete an unreadable device", http.MethodDelete, "/api/devices/1", "", 500, ""},
		{"update an unreadable profile", http.MethodPut, "/api/profiles/1", `{"name":"x"}`, 500, ""},
		{"delete an unreadable profile", http.MethodDelete, "/api/profiles/1", "", 500, ""},
		{"delete an unreadable MIB", http.MethodDelete, "/api/mibs/1", "", 500, ""},
		{"tag an unreadable MIB", http.MethodPut, "/api/mibs/1/tags", `{"tags":["x"]}`, 500, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, s, tt.method, tt.path, tt.body)
			if rec.Code != tt.want {
				t.Errorf("status = %d, want %d (body %q)", rec.Code, tt.want, rec.Body)
			}
			if tt.text != "" && strings.TrimSpace(rec.Body.String()) != tt.text {
				t.Errorf("body = %q, want %q", rec.Body, tt.text)
			}
		})
	}
}
