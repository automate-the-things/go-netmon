package poller

import (
	"context"
	"testing"
	"time"
)

// TestStopClosesTheResultsWhenAConnectionFailsToClose holds Stop to its promise
// to the consumer of Results: it ranges over the channel, and a second Stop
// does nothing, so a Stop that kept the channel open would leave it waiting for
// good.
func TestStopClosesTheResultsWhenAConnectionFailsToClose(t *testing.T) {
	t.Parallel()

	p := New(lifecycleConfig(), nil)
	client, err := p.pool.GetOrCreateWithCredentials(sealedDevice(t, "sw1", silentAgent(t)))
	if err != nil {
		t.Fatalf("create the client: %v", err)
	}
	// A socket closes once, so the Close that Stop makes fails.
	if err := client.Close(); err != nil {
		t.Fatalf("close the client: %v", err)
	}

	if err := p.Stop(); err == nil {
		t.Error("Stop returned nil, want the error from closing the connection")
	}

	select {
	case _, open := <-p.Results():
		if open {
			t.Error("Stop left a result behind, want a closed channel")
		}
	case <-time.After(time.Second):
		t.Error("Stop left the results channel open")
	}
}

// TestStartKeepsADeviceThatIsAlreadyPolled covers a device named both by the
// startup sync, which runs first, and by the local configuration.
func TestStartKeepsADeviceThatIsAlreadyPolled(t *testing.T) {
	t.Parallel()

	cfg := lifecycleConfig()
	local := silentDevice("a", silentAgent(t))
	other := silentDevice("b", silentAgent(t))
	cfg.Devices = append(cfg.Devices, *local, *other)

	p := New(cfg, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	t.Cleanup(func() { _ = p.Stop() })

	if err := p.AddDevice(ctx, silentDevice("a", silentAgent(t))); err != nil {
		t.Fatalf("AddDevice: %v", err)
	}
	synced := registeredWorker(p, "a")

	if err := p.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	if registeredWorker(p, "a") != synced {
		t.Error("Start replaced the running worker of a, which leaves two workers polling it")
	}
	if registeredWorker(p, "b") == nil {
		t.Error("Start did not start b, which nothing polled")
	}
}

// registeredWorker returns the worker that polls name, or nil.
func registeredWorker(p *Poller, name string) *worker {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.liveWorker(name)
}
