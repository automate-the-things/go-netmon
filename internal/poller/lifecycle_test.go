package poller

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/logging"
)

// silentAgent binds a real UDP socket on loopback and never answers it, so a
// worker pointed at it spends its full SNMP retry budget in every poll. It is
// the in-process stand-in for an unreachable device.
func silentAgent(t *testing.T) string {
	t.Helper()

	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("bind silent agent: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	return conn.LocalAddr().String()
}

// eventLimit is how long a test waits for something that must happen; only a failing test reaches it.
const eventLimit = 10 * time.Second

// askedAgent is a silentAgent that also closes the channel it returns when the first request arrives.
func askedAgent(t *testing.T) (string, <-chan struct{}) {
	t.Helper()

	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("bind silent agent: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	asked := make(chan struct{})
	go func() {
		if _, _, err := conn.ReadFrom(make([]byte, 1)); err == nil {
			close(asked)
		}
	}()
	return conn.LocalAddr().String(), asked
}

// awaitAsked waits for the first request to an askedAgent.
func awaitAsked(t *testing.T, asked <-chan struct{}) {
	t.Helper()

	select {
	case <-asked:
	case <-time.After(eventLimit):
		t.Fatal("the worker never sent a request")
	}
}

// awaitWorkers waits until every worker goroutine of p has returned. The limit
// leaves room for a poll in flight to spend its whole SNMP budget.
func awaitWorkers(t *testing.T, p *Poller, msg string) {
	t.Helper()

	returned := make(chan struct{})
	go func() {
		p.wg.Wait()
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(30 * time.Second):
		t.Fatal(msg)
	}
}

// lifecycleConfig is a poller configuration whose SNMP budget is long enough
// that a control-plane call which waited for it would be obvious.
func lifecycleConfig() *config.Config {
	cfg := &config.Config{}
	cfg.Global.DefaultPollInterval = 30
	cfg.Global.MaxWorkers = 4
	cfg.Global.SNMPTimeout = 5
	cfg.Global.SNMPRetries = 2
	return cfg
}

func silentDevice(name, address string) *config.Device {
	device := pollableDevice(name, address)
	device.PollInterval = 30
	return device
}

// TestRemoveDeviceDoesNotWaitForAnInFlightPoll is the regression for the
// poller's control API stalling behind a dead device. RemoveDevice used to hold
// the poller lock while closing an SNMP client, and closing that client waited
// for the request it had in flight — the full timeout × retries budget.
func TestRemoveDeviceDoesNotWaitForAnInFlightPoll(t *testing.T) {
	t.Parallel()

	p := NewWithExporter(lifecycleConfig(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := p.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop() })

	address, asked := askedAgent(t)
	if err := p.AddDevice(ctx, silentDevice("bastion", address)); err != nil {
		t.Fatalf("AddDevice: %v", err)
	}

	// Let the worker get into its first, never-answered request.
	awaitAsked(t, asked)

	start := time.Now()
	if err := p.RemoveDevice("bastion"); err != nil {
		t.Fatalf("RemoveDevice: %v", err)
	}
	elapsed := time.Since(start)

	budget := time.Duration(lifecycleConfig().Global.SNMPTimeout) * time.Second
	if elapsed >= budget {
		t.Fatalf("RemoveDevice took %v: it waited for the device's SNMP budget (%v per attempt)", elapsed, budget)
	}
	if p.pool.Size() != 0 {
		t.Errorf("pool size = %d, want the removed device's client released", p.pool.Size())
	}
}

// TestRemoveDeviceDoesNotBlockAnotherDevice states the head-of-line guarantee
// on the poller's control plane: removing a dead device must not delay a
// registration that has nothing to do with it.
func TestRemoveDeviceDoesNotBlockAnotherDevice(t *testing.T) {
	t.Parallel()

	p := NewWithExporter(lifecycleConfig(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := p.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop() })

	address, asked := askedAgent(t)
	if err := p.AddDevice(ctx, silentDevice("bastion", address)); err != nil {
		t.Fatalf("AddDevice: %v", err)
	}
	awaitAsked(t, asked)

	removed := make(chan struct{})
	go func() {
		defer close(removed)
		_ = p.RemoveDevice("bastion")
	}()

	start := time.Now()
	if err := p.AddDevice(ctx, silentDevice("other", silentAgent(t))); err != nil {
		t.Fatalf("AddDevice for an unrelated device: %v", err)
	}
	budget := time.Duration(lifecycleConfig().Global.SNMPTimeout) * time.Second
	if elapsed := time.Since(start); elapsed >= budget {
		t.Errorf("registering an unrelated device waited %v behind a dead device's removal", elapsed)
	}

	<-removed
}

// TestRemoveDeviceStopsPolling is the goroutine-leak regression: every worker
// used to share the poller's single stop channel, so removing a device only
// forgot it — the goroutine kept polling for the life of the process, and each
// device update leaked another one.
func TestRemoveDeviceStopsPolling(t *testing.T) {
	t.Parallel()

	cfg := lifecycleConfig()
	cfg.Global.SNMPTimeout = 1
	cfg.Global.SNMPRetries = 0

	var sink safeBuffer
	logger, err := logging.NewWithWriter(
		config.LoggingConfig{Level: "debug", Format: "text", Output: "stdout"}, &sink)
	if err != nil {
		t.Fatalf("NewWithWriter: %v", err)
	}

	p := NewWithExporter(cfg, nil, nil, WithLogger(logger))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := p.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop() })

	device := silentDevice("bastion", silentAgent(t))
	device.PollInterval = 1 // poll every second so a survivor shows up quickly
	if err := p.AddDevice(ctx, device); err != nil {
		t.Fatalf("AddDevice: %v", err)
	}

	// The first poll must have started, or there is nothing to prove stopped.
	waitFor(t, eventLimit, func() bool {
		return strings.Contains(sink.String(), "polling scalar OID chunk")
	}, "the worker never polled")

	if err := p.RemoveDevice("bastion"); err != nil {
		t.Fatalf("RemoveDevice: %v", err)
	}

	awaitWorkers(t, p, "the worker goroutine outlived its device")
}

// TestWorkerOutlivesTheRequestThatAddedIt keeps a device registered through the
// control API from being stopped the moment that HTTP request returns. The
// worker's lifetime is the poller's, not the caller's.
func TestWorkerOutlivesTheRequestThatAddedIt(t *testing.T) {
	t.Parallel()

	cfg := lifecycleConfig()
	cfg.Global.SNMPTimeout = 1
	cfg.Global.SNMPRetries = 0

	var sink safeBuffer
	logger, err := logging.NewWithWriter(
		config.LoggingConfig{Level: "debug", Format: "text", Output: "stdout"}, &sink)
	if err != nil {
		t.Fatalf("NewWithWriter: %v", err)
	}

	p := NewWithExporter(cfg, nil, nil, WithLogger(logger))
	pollerCtx, cancelPoller := context.WithCancel(context.Background())
	defer cancelPoller()

	if err := p.Start(pollerCtx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop() })

	// A request context, as the control API hands one to AddDevice.
	requestCtx, endRequest := context.WithCancel(context.Background())

	device := silentDevice("bastion", silentAgent(t))
	device.PollInterval = 1
	if err := p.AddDevice(requestCtx, device); err != nil {
		t.Fatalf("AddDevice: %v", err)
	}

	// The request ends, as it does the instant the handler writes its response.
	endRequest()

	waitFor(t, eventLimit, func() bool {
		return strings.Count(sink.String(), "polling scalar OID chunk") >= 2
	}, "the worker stopped when the request that added it returned")
}

// TestAddDeviceRefusesAnAbandonedRequest keeps a caller that has already given
// up from leaving a worker behind.
func TestAddDeviceRefusesAnAbandonedRequest(t *testing.T) {
	t.Parallel()

	p := NewWithExporter(lifecycleConfig(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := p.AddDevice(ctx, silentDevice("bastion", "127.0.0.1:1"))
	if err == nil {
		t.Fatal("AddDevice accepted a canceled request")
	}
	if !strings.Contains(err.Error(), "bastion") {
		t.Errorf("error = %q, want it to name the device", err)
	}
	if p.GetWorkerStatus()["bastion"].DeviceName != "" {
		t.Error("a worker was started for a canceled request")
	}
}

func TestRemoveDeviceRejectsUnknownDevice(t *testing.T) {
	t.Parallel()

	p := NewWithExporter(lifecycleConfig(), nil, nil)

	err := p.RemoveDevice("nobody")
	if err == nil {
		t.Fatal("RemoveDevice accepted a device that was never added")
	}
	if !strings.Contains(err.Error(), "nobody") {
		t.Errorf("error = %q, want it to name the device", err)
	}
}

// TestWithLoggerGatesPollTracing is the poller half of the log-level guarantee:
// the per-OID tracing on the polling path is silent at "info" and speaks at
// "debug".
func TestWithLoggerGatesPollTracing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		level     string
		wantTrace bool
	}{
		{"info is silent", "info", false},
		{"debug traces the poll", "debug", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cfg := lifecycleConfig()
			cfg.Global.SNMPTimeout = 1
			cfg.Global.SNMPRetries = 0

			var sink safeBuffer
			logger, err := logging.NewWithWriter(
				config.LoggingConfig{Level: tt.level, Format: "json", Output: "stdout"}, &sink)
			if err != nil {
				t.Fatalf("NewWithWriter: %v", err)
			}

			p := NewWithExporter(cfg, nil, nil, WithLogger(logger))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			if err := p.Start(ctx); err != nil {
				t.Fatalf("Start: %v", err)
			}
			t.Cleanup(func() { _ = p.Stop() })

			if err := p.AddDevice(ctx, silentDevice("bastion", silentAgent(t))); err != nil {
				t.Fatalf("AddDevice: %v", err)
			}

			if tt.wantTrace {
				waitFor(t, eventLimit, func() bool {
					return strings.Contains(sink.String(), "classified OIDs")
				}, "debug level produced no poll tracing")
				return
			}

			// A whole poll has run once its result arrives.
			awaitPollResults(t, p, []string{"bastion"}, eventLimit)
			if out := sink.String(); strings.Contains(out, "classified OIDs") ||
				strings.Contains(out, "polling scalar OID chunk") {
				t.Errorf("info level emitted debug tracing: %q", out)
			}
		})
	}
}

// TestNewDiscardsWithoutALogger keeps the debug statements on the polling path
// free for a caller that never configured logging.
func TestNewDiscardsWithoutALogger(t *testing.T) {
	t.Parallel()

	p := New(lifecycleConfig(), nil)
	if p.logger == nil {
		t.Fatal("a poller built without a logger has none, so its call sites would panic")
	}
	if p.logger.Enabled(context.Background(), slog.LevelError) {
		t.Error("a poller built without a logger emits records")
	}
}

// waitFor polls cond until it holds or the timeout expires.
func waitFor(t *testing.T, timeout time.Duration, cond func() bool, msg string) {
	t.Helper()

	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("%s (waited %v)", msg, timeout)
}

// safeBuffer is a bytes.Buffer that a worker goroutine may write to while the
// test reads it.
type safeBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *safeBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *safeBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestAPollThatOutlivedItsDeviceReportsNothing checks a poll finishing after its device was removed exports and reports nothing.
func TestAPollThatOutlivedItsDeviceReportsNothing(t *testing.T) {
	t.Parallel()

	p := NewWithExporter(lifecycleConfig(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := p.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop() })

	address, asked := askedAgent(t)
	if err := p.AddDevice(ctx, silentDevice("bastion", address)); err != nil {
		t.Fatalf("AddDevice: %v", err)
	}

	// Into the first, never-answered request.
	awaitAsked(t, asked)

	if err := p.RemoveDevice("bastion"); err != nil {
		t.Fatalf("RemoveDevice: %v", err)
	}

	// The worker returns only once that poll has reached its report.
	awaitWorkers(t, p, "the poll of the removed device never finished")
	select {
	case result := <-p.Results():
		if result != nil && result.DeviceName == "bastion" {
			t.Fatalf("the poll of bastion reported after the device was removed "+
				"(error: %v); its samples were stamped before the replacement "+
				"worker's and arrive after them", result.Error)
		}
	default:
	}
}

// TestAddDeviceWaitsForTheSameNameToFinishRetiring holds a removal at its commit barrier and checks re-adding waits.
func TestAddDeviceWaitsForTheSameNameToFinishRetiring(t *testing.T) {
	p := NewWithExporter(lifecycleConfig(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := p.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop() })

	const device = "pool-race-fixture"
	address := silentAgent(t)
	if err := p.AddDevice(ctx, silentDevice(device, address)); err != nil {
		t.Fatalf("AddDevice: %v", err)
	}

	p.mu.RLock()
	w := p.liveWorker(device)
	p.mu.RUnlock()
	if w == nil {
		t.Fatal("no worker was registered for the fixture device")
	}

	// Park the removal at its commit barrier, holding the window open.
	w.commitMu.Lock()

	removed := make(chan error, 1)
	go func() { removed <- p.RemoveDevice(device) }()

	// Wait for the removal to leave the worker map, on its way to the barrier.
	deadline := time.Now().Add(eventLimit)
	for time.Now().Before(deadline) {
		p.mu.RLock()
		stillListed := p.liveWorker(device) != nil
		p.mu.RUnlock()
		if !stillListed {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// The name is now free in the worker map but its pool entry is not yet
	// retired. A replacement must not take it.
	added := make(chan error, 1)
	go func() { added <- p.AddDevice(ctx, silentDevice(device, address)) }()

	select {
	case err := <-added:
		w.commitMu.Unlock()
		<-removed
		t.Fatalf("AddDevice returned (%v) while the same name was still retiring: "+
			"the replacement takes a client the removal is about to close, and "+
			"ensureClient never reacquires once its field is set", err)
	case <-time.After(200 * time.Millisecond):
	}

	// Let the removal finish; the registration may then proceed.
	w.commitMu.Unlock()

	if err := <-removed; err != nil {
		t.Errorf("RemoveDevice: %v", err)
	}
	select {
	case err := <-added:
		if err != nil {
			t.Errorf("AddDevice after the retirement finished: %v", err)
		}
	case <-time.After(eventLimit):
		t.Fatal("AddDevice never completed after the removal released the name")
	}
}

// TestAddDeviceNeverInstallsAWorkerOntoAClaimedName races registrations against a parked removal; 600 iterations detect a broken gate.
func TestAddDeviceNeverInstallsAWorkerOntoAClaimedName(t *testing.T) {
	t.Parallel()

	p := NewWithExporter(lifecycleConfig(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := p.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop() })

	const device = "claimed-name"
	address := silentAgent(t)

	for i := 0; i < addRemoveRaces; i++ {
		if err := p.AddDevice(ctx, silentDevice(device, address)); err != nil {
			t.Fatalf("iteration %d: seeding AddDevice: %v", i, err)
		}

		p.mu.RLock()
		w := p.liveWorker(device)
		p.mu.RUnlock()
		if w == nil {
			t.Fatalf("iteration %d: no worker was registered", i)
		}

		// Park the removal at its commit barrier before either call starts.
		w.commitMu.Lock()

		removed := make(chan error, 1)
		added := make(chan error, concurrentAdders)
		var start sync.WaitGroup
		start.Add(1)
		for a := 0; a < concurrentAdders; a++ {
			go func() {
				start.Wait()
				added <- p.AddDevice(ctx, silentDevice(device, address))
			}()
		}
		go func() { removed <- p.RemoveDevice(device) }()
		start.Done()

		// RemoveDevice deletes the worker and claims the name under one hold of
		// p.mu, so the two are never both true unless a registration put the
		// worker back while the claim was up.
		violated := false
		deadline := time.Now().Add(raceObservationWindow)
		for time.Now().Before(deadline) {
			p.mu.RLock()
			// Claimed means a removal holds the name, not merely that the key exists.
			entry := p.registry[device]
			claimed := entry != nil && entry.retired != nil
			listed := entry.live()
			p.mu.RUnlock()
			if claimed && listed {
				violated = true
				break
			}
			runtime.Gosched()
		}

		w.commitMu.Unlock()
		if err := <-removed; err != nil {
			t.Fatalf("iteration %d: RemoveDevice: %v", i, err)
		}
		installed := 0
		for a := 0; a < concurrentAdders; a++ {
			if err := <-added; err == nil {
				installed++
			}
		}

		if violated {
			t.Fatalf("iteration %d: a worker was registered for %s while an "+
				"unfinished removal still held the name: it takes the client "+
				"that removal is about to close, and ensureClient never "+
				"reacquires once its field is set", i, device)
		}

		// At most one registration installs a worker. None does if every adder
		// reached the lock before the removal and was refused by the seeded
		// worker; one does if any of them waited the removal out. Two would
		// mean the name stopped being exclusive.
		if installed > 1 {
			t.Fatalf("iteration %d: %d of %d registrations installed a worker "+
				"for one name", i, installed, concurrentAdders)
		}
		if installed == 1 {
			if err := p.RemoveDevice(device); err != nil {
				t.Fatalf("iteration %d: cleanup RemoveDevice: %v", i, err)
			}
		}
	}
}

// addRemoveRaces and raceObservationWindow size the race above: how many times
// the pair is run, and how long each run is watched before the parked removal
// is released. The window only has to outlast one contested lock handoff.
const (
	addRemoveRaces        = 600
	concurrentAdders      = 16
	raceObservationWindow = 2 * time.Millisecond
)
