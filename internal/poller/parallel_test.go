package poller

import (
	"context"
	"testing"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/config"
)

// TestASilentDeviceDoesNotDelayAnother polls a device that never answers beside
// one that does. The answering device must be polled again while the first poll
// of the silent one still waits, which a loop over the devices could not do.
func TestASilentDeviceDoesNotDelayAnother(t *testing.T) {
	t.Parallel()

	cfg := lifecycleConfig()
	cfg.Global.SNMPTimeout = 5
	cfg.Global.SNMPRetries = 0
	cfg.Devices = []config.Device{
		*silentDevice("silent", silentAgent(t)),
		agentDevice("answering", pollingAgent(t, "answering")),
	}

	p := New(cfg, nil)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { _ = p.Stop() })
	t.Cleanup(cancel)

	if err := p.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	deadline := time.After(10 * time.Second)
	for answered := 0; answered < 2; {
		select {
		case result := <-p.Results():
			if result.DeviceName == "silent" {
				t.Fatalf("the silent device reported after %d results of the other one, want 2 first", answered)
			}
			if result.Error != nil {
				t.Fatalf("the answering device failed: %v", result.Error)
			}
			answered++
		case <-deadline:
			t.Fatalf("the answering device reported %d times in 10s, want 2", answered)
		}
	}
}
