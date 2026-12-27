package poller

import (
	"context"
	"sync"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/credential"
	"github.com/jeremyhahn/go-netmon/internal/snmp"
)

// sealedDevice returns a device and its sealed credentials, as a worker holds
// them.
func sealedDevice(t *testing.T, name, address string) (*config.Device, *snmp.Credentials) {
	t.Helper()

	device := silentDevice(name, address)
	creds, err := snmp.SealCredentials(context.Background(), credential.Default(), device)
	if err != nil {
		t.Fatalf("seal credentials: %v", err)
	}
	t.Cleanup(func() { _ = creds.Destroy() })
	return device, creds
}

// idleWorker registers a worker for device without running its loop, so the
// test decides when its first poll creates the client.
func idleWorker(t *testing.T, p *Poller, device *config.Device) *worker {
	t.Helper()

	w, err := p.newWorker(device)
	if err != nil {
		t.Fatalf("newWorker: %v", err)
	}
	w.health = newReachability(device.Name, w.interval)

	p.mu.Lock()
	defer p.mu.Unlock()
	p.registry[device.Name] = &registration{worker: w}
	return w
}

// noAuthDevice is an SNMPv3 noAuthNoPriv device. It has no secret to open, so
// destroyed credentials do not stop its client from being created.
func noAuthDevice(name, address string) *config.Device {
	return &config.Device{
		Name:         name,
		Address:      address,
		SNMPVersion:  "3",
		Username:     "monitor",
		PollInterval: 30,
		Enabled:      true,
	}
}

func TestARemovedDeviceGetsNoClient(t *testing.T) {
	t.Parallel()

	p := New(lifecycleConfig(), nil)
	t.Cleanup(func() { _ = p.Stop() })
	w := idleWorker(t, p, noAuthDevice("sw1", silentAgent(t)))

	if err := p.RemoveDevice("sw1"); err != nil {
		t.Fatalf("RemoveDevice: %v", err)
	}
	if err := w.ensureClient(); err == nil {
		t.Error("ensureClient returned nil for a removed device")
	}
	if size := p.pool.Size(); size != 0 {
		t.Errorf("the pool holds %d clients after the removal, want none", size)
	}
}

// TestRemovalDuringTheFirstPollLeavesNoClient runs the removal and the client's
// creation at the same time, so the removal can fall on either side of it.
func TestRemovalDuringTheFirstPollLeavesNoClient(t *testing.T) {
	t.Parallel()

	p := New(lifecycleConfig(), nil)
	t.Cleanup(func() { _ = p.Stop() })
	address := silentAgent(t)

	for range 50 {
		w := idleWorker(t, p, noAuthDevice("sw1", address))

		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = w.ensureClient()
		}()
		if err := p.RemoveDevice("sw1"); err != nil {
			t.Errorf("RemoveDevice: %v", err)
		}
		wg.Wait()

		if size := p.pool.Size(); size != 0 {
			t.Fatalf("the pool holds %d clients after the removal, want none", size)
		}
	}
}
