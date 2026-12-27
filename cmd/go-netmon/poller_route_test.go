package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/api"
	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/poller"
	"github.com/jeremyhahn/go-netmon/internal/testsupport"
	webapi "github.com/jeremyhahn/go-netmon/internal/webui/api"
	"github.com/jeremyhahn/go-netmon/internal/webui/client"
	"github.com/jeremyhahn/go-netmon/internal/webui/storage"
)

// specialNames are device names that a URL path does not carry as they are.
var specialNames = []string{
	"core?west", "core#west", "core%west", "core%2Fwest", "core west", "core/west", "core/status", "core//west",
	"core/", "/core", "core/../west", "status", ".", "..", "../core", "core+west", "core;west", "kérn",
}

// startPoller serves the poller's control API and returns the poller and the web UI's client for it.
func startPoller(t *testing.T) (*poller.Poller, *client.PollerClient) {
	t.Helper()

	cfg := &config.Config{Global: config.GlobalConfig{DefaultPollInterval: 60, SNMPTimeout: 1}}
	poll := poller.New(cfg, nil)
	t.Cleanup(func() { _ = poll.Stop() })

	handler := api.NewPollerControlHandler(poll, cfg)
	mux := http.NewServeMux()
	mux.HandleFunc("/api/poller/devices", handler.HandleRegisterDevice)
	mux.HandleFunc(pollerDevicePath, pollerDeviceHandler(handler))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return poll, client.NewPollerClient(server.URL, 5*time.Second)
}

// silentDevice is a device at an address that answers nothing.
func silentDevice(name string, interval int) *storage.Device {
	access := testsupport.PollableAccess()
	return &storage.Device{
		Name: name, Address: "127.0.0.1", Port: 9, PollInterval: &interval,
		SNMPVersion: "v" + access.SNMPVersion, Community: access.Community,
		Username: access.Username, AuthProtocol: access.AuthProtocol, AuthPassword: access.AuthPassword,
		PrivProtocol: access.PrivProtocol, PrivPassword: access.PrivPassword,
	}
}

// intervals returns the interval of every polled device by name.
func intervals(poll *poller.Poller) map[string]time.Duration {
	polled := map[string]time.Duration{}
	for name, worker := range poll.GetWorkerStatus() {
		polled[name] = worker.Interval
	}
	return polled
}

// TestADeviceNameReachesThePollerUnchanged: update, status and remove of a name with special characters touch that device and no other.
func TestADeviceNameReachesThePollerUnchanged(t *testing.T) {
	t.Parallel()

	for _, name := range specialNames {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			poll, c := startPoller(t)
			ctx := t.Context()
			want := map[string]time.Duration{name: time.Minute}
			for _, other := range []string{"core", "west", "devices"} {
				want[other] = time.Minute
			}
			for registered := range want {
				if err := c.RegisterDevice(ctx, silentDevice(registered, 60), nil, nil); err != nil {
					t.Fatalf("RegisterDevice(%q): %v", registered, err)
				}
			}

			if err := c.UpdateDevice(ctx, silentDevice(name, 120), nil, nil); err != nil {
				t.Errorf("UpdateDevice: %v", err)
			}
			want[name] = 2 * time.Minute
			if got := intervals(poll); !maps.Equal(got, want) {
				t.Errorf("polled after the update = %v, want %v", got, want)
			}

			if status, err := c.GetDeviceStatus(ctx, name); err != nil {
				t.Errorf("GetDeviceStatus: %v", err)
			} else if status.Name != name {
				t.Errorf("status is of %q, want %q", status.Name, name)
			}

			if err := c.RemoveDevice(ctx, name); err != nil {
				t.Errorf("RemoveDevice: %v", err)
			}
			delete(want, name)
			if got := intervals(poll); !maps.Equal(got, want) {
				t.Errorf("polled after the removal = %v, want %v", got, want)
			}
		})
	}
}

// TestAnEmptyDeviceNameReachesNoDevice: without a name the status path would read as the one of a device named "status".
func TestAnEmptyDeviceNameReachesNoDevice(t *testing.T) {
	t.Parallel()

	poll, c := startPoller(t)
	if err := c.RegisterDevice(t.Context(), silentDevice("status", 60), nil, nil); err != nil {
		t.Fatalf("RegisterDevice: %v", err)
	}
	if err := c.UpdateDevice(t.Context(), silentDevice("", 60), nil, nil); err == nil {
		t.Error("UpdateDevice succeeded without a name")
	}
	if status, err := c.GetDeviceStatus(t.Context(), ""); err == nil {
		t.Errorf("GetDeviceStatus without a name answered %+v", status)
	}
	if err := c.RemoveDevice(t.Context(), ""); err == nil {
		t.Error("RemoveDevice succeeded without a name")
	}
	if got := intervals(poll); len(got) != 1 {
		t.Errorf("polled = %v, want only the registered device", got)
	}
}

// startWebUI serves the web UI over the poller's client and returns its URL.
func startWebUI(t *testing.T, c *client.PollerClient) string {
	t.Helper()

	server, err := webapi.NewServer(webapi.Config{DBPath: filepath.Join(t.TempDir(), "webui.db"), PollerClient: c})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		_ = server.Serve(ctx, listener)
	}()
	t.Cleanup(func() {
		cancel()
		<-stopped
		_ = server.Close()
	})
	return "http://" + listener.Addr().String()
}

// writeDevice sends one device request to the web UI and returns the device's ID.
func writeDevice(t *testing.T, method, url, name string, wantStatus int) int64 {
	t.Helper()

	body, err := json.Marshal(silentDevice(name, 60))
	if err != nil {
		t.Fatalf("encode device: %v", err)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(string(body)))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != wantStatus {
		t.Fatalf("%s %s = %d, want %d", method, url, resp.StatusCode, wantStatus)
	}
	var device struct {
		ID int64 `json:"id"`
	}
	if wantStatus != http.StatusNoContent {
		if err := json.NewDecoder(resp.Body).Decode(&device); err != nil {
			t.Fatalf("decode device: %v", err)
		}
	}
	return device.ID
}

// TestChangingADeviceLeavesItsNamesakePolled: "core" is what a URL makes of the path of "core?west".
func TestChangingADeviceLeavesItsNamesakePolled(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, method, newName string
		status                int
		want                  []string
	}{
		{"rename", http.MethodPut, "edge", http.StatusOK, []string{"core", "edge"}},
		{"delete", http.MethodDelete, "", http.StatusNoContent, []string{"core"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			poll, c := startPoller(t)
			devices := startWebUI(t, c) + "/api/devices"
			writeDevice(t, http.MethodPost, devices, "core", http.StatusCreated)
			id := writeDevice(t, http.MethodPost, devices, "core?west", http.StatusCreated)

			writeDevice(t, tt.method, fmt.Sprintf("%s/%d", devices, id), tt.newName, tt.status)
			if got := slices.Sorted(maps.Keys(intervals(poll))); !slices.Equal(got, tt.want) {
				t.Errorf("polled = %v, want %v", got, tt.want)
			}
		})
	}
}
