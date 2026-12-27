package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/webui/storage"
)

// TestADeviceNameIsOneSegmentOfTheURL checks the request line the poller gets
// for a name, and that a plain name is sent as it always was.
func TestADeviceNameIsOneSegmentOfTheURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		segment string
	}{
		{"core-sw_1.example.com", "core-sw_1.example.com"},
		{"core?west", "core%3Fwest"},
		{"core#west", "core%23west"},
		{"core/west", "core%2Fwest"},
		{"a//b", "a%2F%2Fb"},
		{"core%2Fwest", "core%252Fwest"},
		{"core west", "core%20west"},
		{".", "%2E"},
		{"..", "%2E%2E"},
	}

	for _, tt := range tests {
		t.Run(tt.segment, func(t *testing.T) {
			t.Parallel()

			got := make(chan string, 3)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got <- r.Method + " " + r.RequestURI
				_, _ = w.Write([]byte("{}"))
			}))
			t.Cleanup(server.Close)

			client := NewPollerClient(server.URL, 5*time.Second)
			ctx := context.Background()

			if err := client.UpdateDevice(ctx, &storage.Device{Name: tt.name}, nil, nil); err != nil {
				t.Errorf("UpdateDevice: %v", err)
			}
			if _, err := client.GetDeviceStatus(ctx, tt.name); err != nil {
				t.Errorf("GetDeviceStatus: %v", err)
			}
			if err := client.RemoveDevice(ctx, tt.name); err != nil {
				t.Errorf("RemoveDevice: %v", err)
			}
			close(got)

			path := "/api/poller/devices/" + tt.segment
			want := []string{"PUT " + path, "GET " + path + "/status", "DELETE " + path}
			for _, line := range want {
				if sent := <-got; sent != line {
					t.Errorf("request = %q, want %q", sent, line)
				}
			}
		})
	}
}
