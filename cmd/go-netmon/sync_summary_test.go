package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/poller"
)

// TestTheSyncSummaryCountsWhatWasAdded serves a configuration whose only device
// cannot be added, and reads what the sync says it did.
func TestTheSyncSummaryCountsWhatWasAdded(t *testing.T) {
	webui := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(poller.ConfigResponse{
			// No address, so it fails validation.
			Devices: []poller.DeviceConfig{{Name: "broken", SNMPVersion: "v3", Username: "monitor", Enabled: true}},
			Version: 1,
		})
	}))
	defer webui.Close()

	cfg := &config.Config{}
	cfg.Global.DefaultPollInterval = 30
	p := poller.New(cfg, nil)
	defer func() { _ = p.Stop() }()

	logged := captureLog(t)
	if err := syncConfigurationFromWebUI(context.Background(), p, webui.URL); err != nil {
		t.Fatalf("sync: %v", err)
	}

	out := logged.String()
	if strings.Contains(out, "synchronized 1 devices") {
		t.Errorf("the log claims a device that was not added:\n%s", out)
	}
	if want := "0 devices added, 1 failed"; !strings.Contains(out, want) {
		t.Errorf("the log does not say %q:\n%s", want, out)
	}
}
