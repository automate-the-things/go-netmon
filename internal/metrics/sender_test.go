package metrics

import (
	"context"
	"errors"
	"io"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang/snappy"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/prometheus/prometheus/prompb"
)

// sample is one reading for a series named by i, stamped at at.
func sample(i int, at time.Time) *Sample {
	return &Sample{
		Name:      "snmp_test_metric",
		Labels:    map[string]string{"i": strconv.Itoa(i)},
		Value:     float64(i),
		Timestamp: at,
	}
}

// TestOnlyOneRequestIsInFlightAtATime holds each request open so any overlap would be seen.
func TestOnlyOneRequestIsInFlightAtATime(t *testing.T) {
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	var requests atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		now := inFlight.Add(1)
		for {
			peak := maxInFlight.Load()
			if now <= peak || maxInFlight.CompareAndSwap(peak, now) {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
		inFlight.Add(-1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	// batchSize 1 so every Export enqueues a batch of its own, and a short
	// flush interval so the background flusher is competing too.
	exporter, err := NewPrometheusExporter(server.URL, 1, 5*time.Millisecond, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()

	// Twelve producers, which is what a fleet of poll workers looks like.
	var wg sync.WaitGroup
	at := time.Now()
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_ = exporter.Export(context.Background(), []*Sample{sample(i, at)})
		}(i)
	}
	wg.Wait()

	if err := exporter.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	if got := requests.Load(); got == 0 {
		t.Fatal("no requests reached the endpoint, so concurrency was not exercised")
	}
	if got := maxInFlight.Load(); got != 1 {
		t.Errorf("%d requests were in flight at once (of %d), want 1: two writers "+
			"means the order they arrive in is undecided", got, requests.Load())
	}
}

// TestASampleTooOldToLandIsDroppedRatherThanRetriedForever covers the age-out bound.
func TestASampleTooOldToLandIsDroppedRatherThanRetriedForever(t *testing.T) {
	var received atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	exporter, err := NewPrometheusExporter(server.URL, 1000, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()

	exporter.maxSampleAge = time.Minute
	own := privateCounters(exporter)

	// One sample from before the horizon, one from inside it.
	now := time.Now()
	exporter.now = func() time.Time { return now }
	if err := exporter.Export(context.Background(), []*Sample{
		sample(1, now.Add(-2*time.Minute)),
		sample(2, now.Add(-1*time.Second)),
	}); err != nil {
		t.Fatalf("Export: %v", err)
	}

	// The flush must NOT report success: one of the samples it was responsible
	// for was thrown away. A flush returning nil has to mean delivered, or the
	// silent loss this package exists to end reappears at the far end of the
	// pipe.
	var discarded *DroppedError
	if err := exporter.Flush(context.Background()); !errors.As(err, &discarded) {
		t.Fatalf("Flush = %v, want a *DroppedError naming what it threw away", err)
	}
	if discarded.Samples != 1 {
		t.Errorf("Flush reported %d discarded, want 1", discarded.Samples)
	}

	if aged := testutil.ToFloat64(own.dropped.WithLabelValues("aged")); aged != 1 {
		t.Errorf("counted %v samples dropped for AGE, want 1: a clock problem and a "+
			"backpressure problem must not share one number", aged)
	}
	if got := received.Load(); got != 1 {
		t.Errorf("%d requests reached the endpoint, want 1 carrying the fresh sample", got)
	}
}

// TestAFreshSampleIsNotAgedOut is the other side of the same rule: the horizon
// must not discard data from a pipeline that is merely busy.
func TestAFreshSampleIsNotAgedOut(t *testing.T) {
	var received atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	exporter, err := NewPrometheusExporter(server.URL, 1000, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()

	exporter.maxSampleAge = time.Minute
	own := privateCounters(exporter)

	now := time.Now()
	exporter.now = func() time.Time { return now }
	if err := exporter.Export(context.Background(), []*Sample{
		sample(1, now.Add(-59*time.Second)),
		sample(2, now),
	}); err != nil {
		t.Fatalf("Export: %v", err)
	}
	if err := exporter.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	if dropped := testutil.ToFloat64(own.exports.WithLabelValues("dropped")); dropped != 0 {
		t.Errorf("dropped %v samples that were still inside the horizon, want 0", dropped)
	}
	if got := received.Load(); got != 1 {
		t.Errorf("%d requests reached the endpoint, want 1", got)
	}
}

// TestARefusalTheEndpointWillRepeatIsNotRetried: a 4xx other than 429 is not retried.
func TestARefusalTheEndpointWillRepeatIsNotRetried(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	exporter, err := NewPrometheusExporter(server.URL, 1, 10*time.Millisecond, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()

	own := privateCounters(exporter)
	if err := exporter.Export(context.Background(), []*Sample{sample(1, time.Now())}); err != nil {
		t.Fatalf("Export: %v", err)
	}

	deadline := time.Now().Add(eventLimit)
	for time.Now().Before(deadline) {
		if testutil.ToFloat64(own.dropped.WithLabelValues("rejected")) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	if got := testutil.ToFloat64(own.dropped.WithLabelValues("rejected")); got != 1 {
		t.Fatalf("dropped %v samples as rejected, want 1", got)
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("the endpoint saw %d attempts, want exactly 1: a 4xx other than "+
			"429 must not be retried", got)
	}
	if got := exporter.BufferedSamples(); got != 0 {
		t.Errorf("%d samples still queued after a refusal that cannot be retried", got)
	}
}

// TestAnOutageIsRetriedUntilItRecovers: retryable failures are retried until the endpoint returns.
func TestAnOutageIsRetriedUntilItRecovers(t *testing.T) {
	var requests atomic.Int32
	var failing atomic.Bool
	failing.Store(true)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if failing.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	exporter, err := NewPrometheusExporter(server.URL, 1, 10*time.Millisecond, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()

	own := privateCounters(exporter)
	if err := exporter.Export(context.Background(), []*Sample{sample(1, time.Now())}); err != nil {
		t.Fatalf("Export: %v", err)
	}

	// Well past the three attempts the old rule allowed.
	deadline := time.Now().Add(eventLimit)
	for requests.Load() < 6 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := requests.Load(); got < 6 {
		t.Fatalf("the endpoint saw %d attempts, want at least 6: an outage must "+
			"keep being retried", got)
	}
	if got := testutil.ToFloat64(own.exports.WithLabelValues("dropped")); got != 0 {
		t.Fatalf("dropped %v samples during an outage, want 0: they are still "+
			"young enough to be accepted when it ends", got)
	}

	failing.Store(false)
	deadline = time.Now().Add(eventLimit)
	for time.Now().Before(deadline) {
		if exporter.BufferedSamples() == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Errorf("%d samples still queued after the endpoint recovered", exporter.BufferedSamples())
}

// TestAQueuedBatchIsRetriedWithoutNewSamples: the flush tick retries a refused batch.
func TestAQueuedBatchIsRetriedWithoutNewSamples(t *testing.T) {
	var requests atomic.Int32
	var failing atomic.Bool
	failing.Store(true)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if failing.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	exporter, err := NewPrometheusExporter(server.URL, 1, 10*time.Millisecond, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()

	if err := exporter.Export(context.Background(), []*Sample{sample(1, time.Now())}); err != nil {
		t.Fatalf("Export: %v", err)
	}

	// Wait for the first refusal, then recover the endpoint and produce nothing
	// further. Only the tick can drive the retry.
	deadline := time.Now().Add(eventLimit)
	for requests.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if requests.Load() == 0 {
		t.Fatal("the endpoint was never called, so nothing was retried")
	}
	failing.Store(false)

	deadline = time.Now().Add(eventLimit)
	for time.Now().Before(deadline) {
		if exporter.BufferedSamples() == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Errorf("%d samples still queued: a refused batch was never retried without "+
		"new samples arriving to wake the sender", exporter.BufferedSamples())
}

// TestASampleOlderThanOneAlreadyWrittenIsCounted checks the out-of-order counter.
func TestASampleOlderThanOneAlreadyWrittenIsCounted(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	exporter, err := NewPrometheusExporter(server.URL, 1000, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()

	own := privateCounters(exporter)
	at := time.Now()

	// The newer reading is written first, which is what two overlapping polls
	// of one device produce.
	if err := exporter.Export(context.Background(), []*Sample{sample(1, at)}); err != nil {
		t.Fatalf("Export: %v", err)
	}
	if err := exporter.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if got := testutil.ToFloat64(own.outOfOrder); got != 0 {
		t.Fatalf("counted %v out-of-order samples on the first write, want 0", got)
	}

	if err := exporter.Export(context.Background(), []*Sample{sample(1, at.Add(-time.Second))}); err != nil {
		t.Fatalf("Export: %v", err)
	}
	// The stale sample is taken out and dropped on its own, so the flush that
	// carried it reports what it lost rather than succeeding.
	var discarded *DroppedError
	if err := exporter.Flush(context.Background()); !errors.As(err, &discarded) {
		t.Fatalf("Flush = %v, want a *DroppedError for the stale sample", err)
	}

	if got := testutil.ToFloat64(own.outOfOrder); got != 1 {
		t.Errorf("counted %v out-of-order samples, want 1: a reading older than one "+
			"already written for its series is what the endpoint refuses", got)
	}
	if got := testutil.ToFloat64(own.dropped.WithLabelValues("superseded")); got != 1 {
		t.Errorf("counted %v dropped as superseded, want 1", got)
	}

	// The same series again, ascending: not counted.
	if err := exporter.Export(context.Background(), []*Sample{sample(1, at.Add(time.Minute))}); err != nil {
		t.Fatalf("Export: %v", err)
	}
	if err := exporter.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if got := testutil.ToFloat64(own.outOfOrder); got != 1 {
		t.Errorf("counted %v after writing the same series in ascending order, want "+
			"still 1: a repeat is not a violation", got)
	}
}

// TestAnotherSeriesIsNotAnOrderingViolation keeps the check specific. Series
// are independent; one being behind another says nothing.
func TestAnotherSeriesIsNotAnOrderingViolation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	exporter, err := NewPrometheusExporter(server.URL, 1000, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()

	own := privateCounters(exporter)
	at := time.Now()

	if err := exporter.Export(context.Background(), []*Sample{sample(1, at)}); err != nil {
		t.Fatalf("Export: %v", err)
	}
	if err := exporter.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	// A different series, stamped earlier: not counted.
	if err := exporter.Export(context.Background(), []*Sample{sample(2, at.Add(-time.Minute))}); err != nil {
		t.Fatalf("Export: %v", err)
	}
	if err := exporter.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	if got := testutil.ToFloat64(own.outOfOrder); got != 0 {
		t.Errorf("counted %v out-of-order samples across two independent series, want 0", got)
	}
}

// TestExportQueuesWithoutReleasingTheBuffer checks Export still holds bufferLock while blocked on queueMu.
func TestExportQueuesWithoutReleasingTheBuffer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	// A batch size the second export will not reach, so it needs only the buffer.
	const batchSize = 100
	exporter, err := NewPrometheusExporter(server.URL, batchSize, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()

	at := time.Now()
	full := make([]*Sample, batchSize)
	for i := range full {
		full[i] = sample(i, at)
	}

	exporter.queueMu.Lock()

	queuing := make(chan struct{})
	go func() {
		_ = exporter.Export(context.Background(), full)
		close(queuing)
	}()

	select {
	case <-queuing:
		exporter.queueMu.Unlock()
		t.Fatal("Export finished while the queue was held: it did not enqueue at all")
	case <-time.After(100 * time.Millisecond):
	}

	// A slow machine may not have started the first Export yet.
	bufferHeld := func() bool {
		if exporter.bufferLock.TryLock() {
			exporter.bufferLock.Unlock()
			return false
		}
		return true
	}
	waitFor(bufferHeld)
	if !bufferHeld() {
		exporter.queueMu.Unlock()
		<-queuing
		t.Fatal("the first Export does not hold the buffer while it is queueing")
	}

	// The first Export is inside enqueue, waiting for queueMu. The buffer must
	// still be held, so this one -- which only appends -- cannot proceed.
	second := make(chan struct{})
	go func() {
		_ = exporter.Export(context.Background(), []*Sample{sample(9999, at)})
		close(second)
	}()

	select {
	case <-second:
		exporter.queueMu.Unlock()
		<-queuing
		t.Fatal("a second Export took the buffer while the first was still queueing: " +
			"detaching and queueing are not one step, so two callers can detach in " +
			"one order and queue in the other")
	case <-time.After(100 * time.Millisecond):
	}

	exporter.queueMu.Unlock()
	<-queuing
	<-second
}

// TestDepthEvictionDoesNotDiscardAFlushWaiter checks depth eviction steps over barriers.
func TestDepthEvictionDoesNotDiscardAFlushWaiter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	exporter, err := NewPrometheusExporter(server.URL, 10, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()

	waiter := make(chan error, 1)
	at := time.Now()

	// A barrier at the front, then far more samples than the bound behind it.
	exporter.queueMu.Lock()
	exporter.queue = append(exporter.queue, &pending{done: waiter})
	for i := 0; i < exporter.maxBufferSize+10; i++ {
		exporter.queue = append(exporter.queue, &pending{samples: []*Sample{sample(i, at)}})
		exporter.queued++
	}
	exporter.boundQueueLocked()
	barriers := 0
	for _, batch := range exporter.queue {
		if len(batch.samples) == 0 {
			barriers++
		}
	}
	exporter.queueMu.Unlock()

	if barriers != 1 {
		t.Errorf("%d barriers survived depth eviction, want 1", barriers)
	}
	select {
	case err := <-waiter:
		t.Errorf("the flush waiter was completed by depth eviction with %v; its "+
			"work was not what overflowed", err)
	default:
	}
}

// TestAnAbandonedFlushTakesItsBarrierWithIt checks an expired Flush removes its barrier from the queue.
func TestAnAbandonedFlushTakesItsBarrierWithIt(t *testing.T) {
	// A handler that does not answer until the test lets it, so the sender is
	// stuck on the first batch and every barrier behind it waits.
	block := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-block
	}))
	defer server.Close()

	exporter, err := NewPrometheusExporter(server.URL, 1, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()

	// Registered last so it runs first: Close waits on the sender inside this handler.
	defer close(block)

	// Something for the sender to get stuck on.
	if err := exporter.Export(context.Background(), []*Sample{sample(1, time.Now())}); err != nil {
		t.Fatalf("Export: %v", err)
	}

	const abandoned = 50
	for i := 0; i < abandoned; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
		if err := exporter.Flush(ctx); err == nil {
			cancel()
			t.Fatal("Flush succeeded against an endpoint that never answers")
		}
		cancel()
	}

	exporter.queueMu.Lock()
	barriers := 0
	for _, batch := range exporter.queue {
		if len(batch.samples) == 0 {
			barriers++
		}
	}
	exporter.queueMu.Unlock()

	if barriers != 0 {
		t.Errorf("%d barriers left in the queue after %d abandoned flushes, want 0: "+
			"a waiter that has given up must take its barrier with it, or nothing "+
			"ever will", barriers, abandoned)
	}
}

// watermark reports the newest timestamp recorded as written for a series, and whether any was.
func watermark(e *PrometheusExporter, s *Sample) (int64, bool) {
	e.sentMu.Lock()
	defer e.sentMu.Unlock()
	head, ok := e.lastSent[seriesKey(s)]
	return head.at, ok
}

// TestAFailedWriteDoesNotCountAsWritten checks a refused batch never advances the written watermark.
func TestAFailedWriteDoesNotCountAsWritten(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	exporter, err := NewPrometheusExporter(server.URL, 1, 10*time.Millisecond, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()

	exporter.maxSampleAge = time.Hour

	offered := sample(1, time.Now())
	if _, recorded := watermark(exporter, offered); recorded {
		t.Fatal("the series already had a watermark before anything was written")
	}

	own := privateCounters(exporter)
	if err := exporter.Export(context.Background(), []*Sample{offered}); err != nil {
		t.Fatalf("Export: %v", err)
	}

	deadline := time.Now().Add(eventLimit)
	for time.Now().Before(deadline) {
		if testutil.ToFloat64(own.dropped.WithLabelValues("rejected")) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if testutil.ToFloat64(own.dropped.WithLabelValues("rejected")) == 0 {
		t.Fatal("the batch was never refused and discarded, so nothing was tested")
	}

	// THE assertion: nothing landed, so the series has no watermark.
	if at, recorded := watermark(exporter, offered); recorded {
		t.Errorf("the series has a watermark of %d after a batch that was refused "+
			"and discarded: nothing was written for it, so a later reading is not "+
			"late and must not be counted as such", at)
	}
}

// TestDisorderInsideOneBatchIsRepairedNotRefused checks in-batch disorder is sorted, accepted and counted as repaired.
func TestDisorderInsideOneBatchIsRepairedNotRefused(t *testing.T) {
	var accepted atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		accepted.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	exporter, err := NewPrometheusExporter(server.URL, 1000, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()

	own := privateCounters(exporter)
	at := time.Now()

	// One series, newest first, then two readings behind it, on a series
	// nothing has written.
	if err := exporter.Export(context.Background(), []*Sample{
		sample(1, at),
		sample(1, at.Add(-2*time.Second)),
		sample(1, at.Add(-time.Second)),
	}); err != nil {
		t.Fatalf("Export: %v", err)
	}
	if err := exporter.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	if got := testutil.ToFloat64(own.repaired); got != 2 {
		t.Errorf("counted %v repaired samples, want 2: both later readings are "+
			"behind the newest in their own batch", got)
	}
	if got := testutil.ToFloat64(own.outOfOrder); got != 0 {
		t.Errorf("counted %v as refused, want 0: the encoder sorts each series "+
			"before sending, so the endpoint accepts this", got)
	}
	if got := accepted.Load(); got != 1 {
		t.Errorf("the endpoint saw %d accepted requests, want 1 -- if it refused "+
			"this, the distinction being drawn here is wrong", got)
	}
}

// TestABatchInOrderWithinItselfIsNotCounted keeps that specific: a batch
// carrying many readings for one series ascending is the ordinary case.
func TestABatchInOrderWithinItselfIsNotCounted(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	exporter, err := NewPrometheusExporter(server.URL, 1000, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()

	own := privateCounters(exporter)
	at := time.Now()

	if err := exporter.Export(context.Background(), []*Sample{
		sample(1, at.Add(-2*time.Second)),
		sample(1, at.Add(-time.Second)),
		sample(1, at),
	}); err != nil {
		t.Fatalf("Export: %v", err)
	}
	if err := exporter.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	if got := testutil.ToFloat64(own.outOfOrder); got != 0 {
		t.Errorf("counted %v out-of-order samples in an ascending batch, want 0", got)
	}
}

// TestShutdownIsBounded checks Close cancels an in-flight request that never answers.
func TestShutdownIsBounded(t *testing.T) {
	served := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(served) })
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()

	// Registered after server.Close so it runs before it and releases the blocked handler.
	defer close(release)

	exporter, err := NewPrometheusExporter(server.URL, 1, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}

	// ONE batch. Each takes its full sendTimeout when nothing cancels it, so a
	// queue of them would make this test take half an hour to say what one
	// says in thirty seconds.
	exporter.queueMu.Lock()
	exporter.queue = append(exporter.queue, &pending{samples: []*Sample{sample(1, time.Now())}})
	exporter.queued++
	exporter.queueMu.Unlock()
	exporter.signal()

	// Wait until the sender is genuinely inside a request that will not return
	// on its own, which is the state this test exists to bound.
	select {
	case <-served:
	case <-time.After(10 * time.Second):
		t.Fatal("the sender never reached the endpoint, so no request was in flight")
	}

	restore := shutdownBudgetForTest(100 * time.Millisecond)
	defer restore()

	started := time.Now()
	err = exporter.Close()
	elapsed := time.Since(started)

	// Bounded AND honest. A shutdown that gave up on queued samples did not
	// succeed, and returning nil here was the third place in this package
	// where discarding data reported success.
	var discarded *DroppedError
	if !errors.As(err, &discarded) {
		t.Fatalf("Close = %v, want a *DroppedError: it abandoned the batch it "+
			"could not write, and the caller is the only one who can act on that", err)
	}
	if discarded.Samples != 1 {
		t.Errorf("Close reported %d samples discarded, want 1", discarded.Samples)
	}

	// Close's Flush deadline is 10s and cannot be shortened from here, so the
	// floor is about that. The ceiling is what discriminates: an in-flight
	// request that nothing cancels runs to its own 30-second timeout.
	if elapsed > 20*time.Second {
		t.Errorf("Close took %v: the request in flight is not canceled, so the "+
			"shutdown deadline bounds the loop and not the thing holding it up",
			elapsed)
	}
}

// privateCounters gives one exporter its own counters, so assertions are absolute and isolated.
func privateCounters(e *PrometheusExporter) *counters {
	own := &counters{
		exports: prometheus.NewCounterVec(
			prometheus.CounterOpts{Name: "test_exports_total"}, []string{"status"}),
		dropped: prometheus.NewCounterVec(
			prometheus.CounterOpts{Name: "test_dropped_samples_total"}, []string{"reason"}),
		outOfOrder: prometheus.NewCounter(
			prometheus.CounterOpts{Name: "test_out_of_order_total"}),
		repaired: prometheus.NewCounter(
			prometheus.CounterOpts{Name: "test_repaired_order_total"}),
	}
	e.counts = own
	return own
}

// TestTheBacklogGaugeCountsEveryUndeliveredSample checks the sum of buffered, queued and in-flight samples.
func TestTheBacklogGaugeCountsEveryUndeliveredSample(t *testing.T) {
	inFlight := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(inFlight) })
		<-release
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	defer close(release)

	// batchSize 10: a batch of exactly 10 is handed over, anything less stays
	// in the buffer.
	exporter, err := NewPrometheusExporter(server.URL, 10, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()

	at := time.Now()
	batch := make([]*Sample, 10)
	for i := range batch {
		batch[i] = sample(i, at)
	}

	// One batch goes to the sender and is held by the endpoint: in flight.
	if err := exporter.Export(context.Background(), batch); err != nil {
		t.Fatalf("Export: %v", err)
	}
	select {
	case <-inFlight:
	case <-time.After(10 * time.Second):
		t.Fatal("the sender never reached the endpoint, so nothing is in flight")
	}

	// A second batch queues behind it, and three more samples stay in the
	// buffer without reaching the batch size.
	if err := exporter.Export(context.Background(), batch); err != nil {
		t.Fatalf("Export: %v", err)
	}
	if err := exporter.Export(context.Background(), []*Sample{
		sample(100, at), sample(101, at), sample(102, at),
	}); err != nil {
		t.Fatalf("Export: %v", err)
	}

	// 10 in flight + 10 queued + 3 buffered.
	const want = 23
	if got := exporter.BufferedSamples(); got != want {
		t.Errorf("BufferedSamples = %d, want %d (10 in flight, 10 queued, 3 buffered)", got, want)
	}
	if got := testutil.ToFloat64(exportBufferedSamples); got != want {
		t.Errorf("gonetmon_export_buffered_samples = %v, want %d: the gauge and the "+
			"accessor are the same quantity, and an operator watching the gauge "+
			"during a stall sees whichever slice its last writer owned", got, want)
	}
}

// TestExportAfterCloseIsRefusedNotQueued checks Export after Close returns an error.
func TestExportAfterCloseIsRefusedNotQueued(t *testing.T) {
	var received atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	// batchSize 1, so any Export would enqueue a batch of its own.
	exporter, err := NewPrometheusExporter(server.URL, 1, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	if err := exporter.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	var refused *ClosedError
	if err := exporter.Export(context.Background(), []*Sample{sample(1, time.Now())}); !errors.As(err, &refused) {
		t.Fatalf("Export after Close = %v, want a *ClosedError: the sender has "+
			"stopped, so anything accepted now is queued where nothing can send it", err)
	}
	if refused.Samples != 1 {
		t.Errorf("ClosedError named %d samples, want 1", refused.Samples)
	}

	if err := exporter.Flush(context.Background()); !errors.As(err, &refused) {
		t.Errorf("Flush after Close = %v, want a *ClosedError", err)
	}

	// And nothing is left sitting in a queue nobody drains.
	if got := exporter.BufferedSamples(); got != 0 {
		t.Errorf("%d samples queued after Close: they can never be delivered", got)
	}
}

// TestCloseStillFlushesWhatWasAlreadyBuffered guards the other direction: the
// admission check must not refuse Close's own final flush, or shutdown would
// discard the batch it exists to deliver.
func TestCloseStillFlushesWhatWasAlreadyBuffered(t *testing.T) {
	var received atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	// A batch size the sample below will not reach, so it is still in the
	// buffer when Close runs and only Close's flush can deliver it.
	exporter, err := NewPrometheusExporter(server.URL, 100, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	if err := exporter.Export(context.Background(), []*Sample{sample(1, time.Now())}); err != nil {
		t.Fatalf("Export: %v", err)
	}
	if err := exporter.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if got := received.Load(); got != 1 {
		t.Errorf("the endpoint saw %d requests, want 1: Close must still deliver "+
			"what was buffered before it", got)
	}
}

// TestCloseReportsWhatAnUnendingOutageLeftUnwritten checks Close reports a batch still queued at the deadline.
func TestCloseReportsWhatAnUnendingOutageLeftUnwritten(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	exporter, err := NewPrometheusExporter(server.URL, 1, 10*time.Millisecond, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}

	own := privateCounters(exporter)
	if err := exporter.Export(context.Background(), []*Sample{sample(1, time.Now())}); err != nil {
		t.Fatalf("Export: %v", err)
	}

	// Let it be refused a few times, so this is unmistakably the retry path
	// rather than a batch that never reached the endpoint at all.
	deadline := time.Now().Add(eventLimit)
	for requests.Load() < 3 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := requests.Load(); got < 3 {
		t.Fatalf("the endpoint saw %d attempts, want at least 3: the batch is not "+
			"being retried, so this is not the path under test", got)
	}

	restore := shutdownBudgetForTest(50 * time.Millisecond)
	defer restore()

	var unwritten *DroppedError
	if err := exporter.Close(); !errors.As(err, &unwritten) {
		t.Fatalf("Close = %v, want a *DroppedError: the queue it abandoned has no "+
			"sender left and can never be delivered", err)
	}
	if unwritten.Samples != 1 {
		t.Errorf("Close reported %d samples unwritten, want 1", unwritten.Samples)
	}
	if got := testutil.ToFloat64(own.dropped.WithLabelValues("shutdown")); got != 1 {
		t.Errorf("counted %v samples dropped at shutdown, want 1: it goes through "+
			"the same discard path as every other drop, and names its reason", got)
	}
}

// TestOneStaleSampleDoesNotCostTheWholeBatch checks only the stale sample is dropped.
func TestOneStaleSampleDoesNotCostTheWholeBatch(t *testing.T) {
	var delivered atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		raw, err := snappy.Decode(nil, body)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		var request prompb.WriteRequest
		if err := request.Unmarshal(raw); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		for _, ts := range request.Timeseries {
			delivered.Add(int64(len(ts.Samples)))
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	exporter, err := NewPrometheusExporter(server.URL, 1000, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()

	exporter.maxSampleAge = time.Hour
	own := privateCounters(exporter)
	at := time.Now()

	// Establish a head for series 0.
	if err := exporter.Export(context.Background(), []*Sample{sample(0, at)}); err != nil {
		t.Fatalf("Export: %v", err)
	}
	if err := exporter.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	delivered.Store(0)

	// One reading behind that head, among 999 unrelated fresh ones.
	batch := []*Sample{sample(0, at.Add(-time.Minute))}
	for i := 1; i < 1000; i++ {
		batch = append(batch, sample(i, at))
	}
	if err := exporter.Export(context.Background(), batch); err != nil {
		t.Fatalf("Export: %v", err)
	}

	var discarded *DroppedError
	if err := exporter.Flush(context.Background()); !errors.As(err, &discarded) {
		t.Fatalf("Flush = %v, want a *DroppedError naming the one sample it dropped", err)
	}
	if discarded.Samples != 1 {
		t.Errorf("Flush reported %d discarded, want 1", discarded.Samples)
	}

	if got := delivered.Load(); got != 999 {
		t.Errorf("the endpoint received %d samples, want 999: one stale reading "+
			"must not take the batch with it", got)
	}
	if got := testutil.ToFloat64(own.dropped.WithLabelValues("superseded")); got != 1 {
		t.Errorf("dropped %v as superseded, want 1", got)
	}
	if got := testutil.ToFloat64(own.dropped.WithLabelValues("rejected")); got != 0 {
		t.Errorf("dropped %v as rejected, want 0: the request the endpoint saw was "+
			"acceptable, so nothing should have been refused", got)
	}
}

// TestTwoReadingsInOneMillisecondWithDifferentValues checks a same-timestamp conflict is caught.
func TestTwoReadingsInOneMillisecondWithDifferentValues(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	exporter, err := NewPrometheusExporter(server.URL, 1000, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()

	exporter.maxSampleAge = time.Hour
	own := privateCounters(exporter)
	at := time.Now()

	first := &Sample{Name: "snmp_dup", Labels: map[string]string{"d": "1"}, Value: 1, Timestamp: at}
	if err := exporter.Export(context.Background(), []*Sample{first}); err != nil {
		t.Fatalf("Export: %v", err)
	}
	if err := exporter.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	// Same instant, different reading: a duplicate the endpoint refuses.
	conflicting := &Sample{Name: "snmp_dup", Labels: map[string]string{"d": "1"}, Value: 2, Timestamp: at}
	if err := exporter.Export(context.Background(), []*Sample{conflicting}); err != nil {
		t.Fatalf("Export: %v", err)
	}
	var discarded *DroppedError
	if err := exporter.Flush(context.Background()); !errors.As(err, &discarded) {
		t.Fatalf("Flush = %v, want a *DroppedError: same millisecond, different "+
			"value, which the endpoint refuses as a duplicate", err)
	}
	if got := testutil.ToFloat64(own.dropped.WithLabelValues("superseded")); got != 1 {
		t.Errorf("dropped %v as superseded, want 1", got)
	}

	// The same reading offered twice is not a conflict.
	again := &Sample{Name: "snmp_dup", Labels: map[string]string{"d": "1"}, Value: 1, Timestamp: at}
	if err := exporter.Export(context.Background(), []*Sample{again}); err != nil {
		t.Fatalf("Export: %v", err)
	}
	if err := exporter.Flush(context.Background()); err != nil {
		t.Errorf("Flush = %v: the same reading offered twice is accepted by the "+
			"endpoint, so refusing it here discards a sample it would have taken", err)
	}
	if got := testutil.ToFloat64(own.dropped.WithLabelValues("superseded")); got != 1 {
		t.Errorf("dropped %v as superseded, want still 1", got)
	}
}

// TestTwoConflictingReadingsInOneBatchAreNotCollapsedAwaySilently: the first is delivered, the second discarded and reported.
func TestTwoConflictingReadingsInOneBatchAreNotCollapsedAwaySilently(t *testing.T) {
	var delivered atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		raw, err := snappy.Decode(nil, body)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		var request prompb.WriteRequest
		if err := request.Unmarshal(raw); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		for _, ts := range request.Timeseries {
			delivered.Add(int64(len(ts.Samples)))
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	exporter, err := NewPrometheusExporter(server.URL, 1000, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()

	exporter.maxSampleAge = time.Hour
	own := privateCounters(exporter)
	at := time.Now()
	series := map[string]string{"d": "pdu-03"}

	batch := []*Sample{
		{Name: "snmp_dup_in_batch", Labels: series, Value: 100, Timestamp: at},
		{Name: "snmp_dup_in_batch", Labels: series, Value: 150, Timestamp: at},
		{Name: "snmp_dup_in_batch", Labels: series, Value: 200, Timestamp: at.Add(time.Second)},
	}
	if err := exporter.Export(context.Background(), batch); err != nil {
		t.Fatalf("Export: %v", err)
	}

	var discarded *DroppedError
	if err := exporter.Flush(context.Background()); !errors.As(err, &discarded) {
		t.Fatalf("Flush = %v, want a *DroppedError: two of these three readings "+
			"claim one instant with different values, so one cannot be delivered", err)
	}
	if discarded.Samples != 1 {
		t.Errorf("Flush reported %d sample(s) lost, want 1", discarded.Samples)
	}
	if got := testutil.ToFloat64(own.dropped.WithLabelValues("superseded")); got != 1 {
		t.Errorf("dropped %v as superseded, want 1", got)
	}
	if got := testutil.ToFloat64(own.dropped.WithLabelValues("rejected")); got != 0 {
		t.Errorf("dropped %v as rejected, want 0: the request the endpoint saw was "+
			"acceptable, so the batch must not have been refused whole", got)
	}
	if got := testutil.ToFloat64(own.outOfOrder); got != 1 {
		t.Errorf("out_of_order = %v, want 1", got)
	}
	if got := delivered.Load(); got != 2 {
		t.Errorf("delivered %d sample(s), want 2: the conflicting reading is taken "+
			"out, and the other two go through rather than being lost with it", got)
	}
}

// TestTwoReadingsAreTheSameReadingOnlyIfTheEndpointSaysSo covers +0/-0 and identical NaNs (Float64bits identity).
func TestTwoReadingsAreTheSameReadingOnlyIfTheEndpointSaysSo(t *testing.T) {
	deliver := func(t *testing.T, batch []*Sample) (*PrometheusExporter, *counters, int64, error) {
		t.Helper()

		var delivered atomic.Int64
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			raw, err := snappy.Decode(nil, body)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			var request prompb.WriteRequest
			if err := request.Unmarshal(raw); err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			for _, ts := range request.Timeseries {
				delivered.Add(int64(len(ts.Samples)))
			}
			w.WriteHeader(http.StatusNoContent)
		}))
		t.Cleanup(server.Close)

		exporter, err := NewPrometheusExporter(server.URL, 1000, time.Hour, nil)
		if err != nil {
			t.Fatalf("NewPrometheusExporter: %v", err)
		}
		t.Cleanup(func() { _ = exporter.Close() })
		exporter.maxSampleAge = time.Hour

		// Installed before anything is exported, since privateCounters swaps the counter set.
		own := privateCounters(exporter)

		if err := exporter.Export(context.Background(), batch); err != nil {
			t.Fatalf("Export: %v", err)
		}
		flushErr := exporter.Flush(context.Background())
		return exporter, own, delivered.Load(), flushErr
	}

	t.Run("positive and negative zero are two readings", func(t *testing.T) {
		at := time.Now()
		series := map[string]string{"d": "signed-zero"}
		_, own, delivered, err := deliver(t, []*Sample{
			{Name: "snmp_zero", Labels: series, Value: 0, Timestamp: at},
			{Name: "snmp_zero", Labels: series, Value: math.Copysign(0, -1), Timestamp: at},
		})

		var discarded *DroppedError
		if !errors.As(err, &discarded) {
			t.Fatalf("Flush = %v, want a *DroppedError: +0 and -0 have different "+
				"bits, so Prometheus refuses the second as a duplicate", err)
		}
		if got := testutil.ToFloat64(own.dropped.WithLabelValues("superseded")); got != 1 {
			t.Errorf("dropped %v as superseded, want 1", got)
		}
		if delivered != 1 {
			t.Errorf("delivered %d sample(s), want 1", delivered)
		}
	})

	t.Run("the same NaN twice is one reading", func(t *testing.T) {
		at := time.Now()
		series := map[string]string{"d": "not-a-number"}
		_, own, delivered, err := deliver(t, []*Sample{
			{Name: "snmp_nan", Labels: series, Value: math.NaN(), Timestamp: at},
			{Name: "snmp_nan", Labels: series, Value: math.NaN(), Timestamp: at},
		})

		if err != nil {
			t.Fatalf("Flush = %v, want nil: identical bits are the same reading to "+
				"Prometheus, so nothing here needed discarding", err)
		}
		if got := testutil.ToFloat64(own.dropped.WithLabelValues("superseded")); got != 0 {
			t.Errorf("dropped %v as superseded, want 0", got)
		}
		if delivered != 1 {
			t.Errorf("delivered %d sample(s), want 1: the repeat is collapsed, not sent twice", delivered)
		}
	})
}

// TestCloseReportsAFinal4xxThatThrewSamplesAway checks Close reports a non-retryable refusal during the final drain.
func TestCloseReportsAFinal4xxThatThrewSamplesAway(t *testing.T) {
	var refused atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		refused.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	// A batch size the sample will not reach, so nothing is written until
	// Close's own submit hands it to the final drain.
	exporter, err := NewPrometheusExporter(server.URL, 100, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	own := privateCounters(exporter)

	if err := exporter.Export(context.Background(), []*Sample{sample(1, time.Now())}); err != nil {
		t.Fatalf("Export: %v", err)
	}

	var lost *DroppedError
	if err := exporter.Close(); !errors.As(err, &lost) {
		t.Fatalf("Close = %v, want a *DroppedError: the final write was refused "+
			"for a reason that cannot be retried, and the batch was thrown away", err)
	}
	if lost.Samples != 1 {
		t.Errorf("Close reported %d samples lost, want 1", lost.Samples)
	}
	if got := refused.Load(); got == 0 {
		t.Error("the endpoint was never called, so nothing was refused and this " +
			"test proved nothing")
	}
	if got := testutil.ToFloat64(own.dropped.WithLabelValues("rejected")); got != 1 {
		t.Errorf("counted %v dropped as rejected, want 1: the reason is still its "+
			"own, it is being shut down that makes it Close's business", got)
	}
}

// TestEveryLabelledExportCounterPublishesZeroBeforeAnythingHappens checks every reason and status child exists at zero.
func TestEveryLabelledExportCounterPublishesZeroBeforeAnythingHappens(t *testing.T) {
	// A private registry, not the package's: the shared counters have had
	// children created by every other test in this package, so asserting on
	// them would pass whether or not anything pre-creates anything.
	own := &counters{
		exports: prometheus.NewCounterVec(
			prometheus.CounterOpts{Name: "zero_children_exports_total"}, []string{"status"}),
		dropped: prometheus.NewCounterVec(
			prometheus.CounterOpts{Name: "zero_children_dropped_total"}, []string{"reason"}),
	}
	registry := prometheus.NewRegistry()
	registry.MustRegister(own.exports, own.dropped)

	publishZeroChildren(own)

	published := map[string]map[string]float64{}
	families, err := registry.Gather()
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	for _, family := range families {
		values := map[string]float64{}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				values[label.GetValue()] = metric.GetCounter().GetValue()
			}
		}
		published[family.GetName()] = values
	}

	// Spelled out independently of dropReasons and exportOutcomes, the set under test.
	for name, want := range map[string][]string{
		"zero_children_dropped_total": {"aged", "depth", "rejected", "superseded", "shutdown"},
		"zero_children_exports_total": {"success", "error"},
	} {
		got := published[name]
		if len(got) != len(want) {
			t.Errorf("%s publishes %d children (%v), want %d (%v)",
				name, len(got), slices.Sorted(maps.Keys(got)), len(want), want)
			continue
		}
		for _, label := range want {
			value, exists := got[label]
			if !exists {
				t.Errorf("%s{%s} was never created, so nothing scrapes it and no "+
					"alert can fire on it until the first time it moves", name, label)
				continue
			}
			if value != 0 {
				t.Errorf("%s{%s} = %v, want 0", name, label, value)
			}
		}
	}
}

// zeroChildrenChildEnv marks the re-executed copy of the test below.
const zeroChildrenChildEnv = "GONETMON_ZERO_CHILDREN_CHILD"

// TestRegistrationItselfPublishesTheChildren re-execs the test binary so only package init has touched the counters.
func TestRegistrationItselfPublishesTheChildren(t *testing.T) {
	if os.Getenv(zeroChildrenChildEnv) == "1" {
		assertSharedChildrenPublished(t)
		return
	}

	child := exec.Command(os.Args[0], "-test.run", "^"+t.Name()+"$", "-test.v")
	child.Env = append(os.Environ(), zeroChildrenChildEnv+"=1")
	out, err := child.CombinedOutput()
	if err != nil {
		t.Fatalf("registration did not pre-create the /metrics children.\n"+
			"Run in a fresh process, where only package initialisation has touched "+
			"the counters:\n%s", out)
	}
}

// assertSharedChildrenPublished checks the counters /metrics actually serves.
// Only meaningful in a process where no other test has run; see above.
func assertSharedChildrenPublished(t *testing.T) {
	t.Helper()

	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}

	published := map[string]map[string]float64{}
	for _, family := range families {
		values := map[string]float64{}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				values[label.GetValue()] = metric.GetCounter().GetValue()
			}
		}
		published[family.GetName()] = values
	}

	// Spelled out for the same reason as the test above: taken from
	// dropReasons, the assertion would move whenever the thing it checks does.
	for name, want := range map[string][]string{
		"gonetmon_export_dropped_samples_total": {"aged", "depth", "rejected", "superseded", "shutdown"},
		"gonetmon_exports_total":                {"success", "error"},
	} {
		got := published[name]
		for _, label := range want {
			value, exists := got[label]
			if !exists {
				t.Errorf("%s{%s} is not published by a freshly started process, so an "+
					"alert on it cannot fire and an absent series no longer means "+
					"the build lacks the counter", name, label)
				continue
			}
			if value != 0 {
				t.Errorf("%s{%s} = %v in a fresh process, want 0", name, label, value)
			}
		}
	}
}

// heldEndpoint is a recorder that holds every request until the test answers it.
type heldEndpoint struct {
	recorder
	arrived  chan int
	answers  chan int
	released chan struct{}
}

// newHeldExporter returns an exporter writing to a held endpoint in requests of
// ten samples. Nothing is flushed by the clock, so a test decides every step.
func newHeldExporter(t *testing.T) (*PrometheusExporter, *heldEndpoint) {
	t.Helper()
	endpoint := &heldEndpoint{
		arrived:  make(chan int),
		answers:  make(chan int),
		released: make(chan struct{}),
	}
	endpoint.refuse = func(index int) int {
		select {
		case endpoint.arrived <- index:
		case <-endpoint.released:
			return 0
		}
		select {
		case status := <-endpoint.answers:
			return status
		case <-endpoint.released:
			return 0
		}
	}
	server := httptest.NewServer(endpoint.handler(t))
	exporter, err := NewPrometheusExporter(server.URL, 10, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	t.Cleanup(func() {
		// Released first: Close waits for the request the endpoint is holding.
		close(endpoint.released)
		_ = exporter.Close()
		server.Close()
	})
	return exporter, endpoint
}

// waitRequest waits for the next request to reach the endpoint and returns it.
func (h *heldEndpoint) waitRequest(t *testing.T) receivedRequest {
	t.Helper()
	index := receive(t, h.arrived, "a request to reach the endpoint")
	return h.taken()[index]
}

// answer lets the held request go with status.
func (h *heldEndpoint) answer(t *testing.T, status int) {
	t.Helper()
	select {
	case h.answers <- status:
	case <-time.After(10 * time.Second):
		t.Fatal("no request was waiting for an answer")
	}
}

// receive waits for a value, and fails the test when none comes.
func receive[T any](t *testing.T, from <-chan T, what string) T {
	t.Helper()
	select {
	case value := <-from:
		return value
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

// catalogBase is the first series number of a test catalog; telemetry starts at 0.
const catalogBase = 1000

// samplesFrom returns n samples of consecutive series starting at first.
func samplesFrom(first, n int, at time.Time) []*Sample {
	samples := make([]*Sample, 0, n)
	for i := first; i < first+n; i++ {
		samples = append(samples, sample(i, at))
	}
	return samples
}

// carriesCatalog reports whether a request held catalog rows, and fails the
// test when they shared it with telemetry.
func carriesCatalog(t *testing.T, request receivedRequest) bool {
	t.Helper()
	rows := 0
	for key := range request.series {
		if i, err := strconv.Atoi(key); err == nil && i >= catalogBase {
			rows++
		}
	}
	if rows != 0 && rows != len(request.series) {
		t.Errorf("a request carried %d catalog series of %d: the catalog shared it with telemetry",
			rows, len(request.series))
	}
	return rows > 0
}

// startCatalog calls SendCatalog on its own goroutine and returns its answer.
func startCatalog(ctx context.Context, e *PrometheusExporter, rows []*Sample) <-chan error {
	answer := make(chan error, 1)
	go func() { answer <- e.SendCatalog(ctx, rows) }()
	return answer
}

// startFlush calls Flush on its own goroutine and returns its answer.
func startFlush(e *PrometheusExporter) <-chan error {
	answer := make(chan error, 1)
	go func() { answer <- e.Flush(context.Background()) }()
	return answer
}

// queuedEntries counts the queue entries of one kind.
func queuedEntries(e *PrometheusExporter, kind func(*pending) bool) int {
	e.queueMu.Lock()
	defer e.queueMu.Unlock()
	count := 0
	for _, entry := range e.queue {
		if kind(entry) {
			count++
		}
	}
	return count
}

func isCatalog(p *pending) bool { return len(p.catalog) > 0 }

// waitQueued waits until the queue holds an entry of one kind.
func waitQueued(t *testing.T, e *PrometheusExporter, kind func(*pending) bool, what string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for queuedEntries(e, kind) == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%s was never queued", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// mustExport exports samples and fails the test when they are refused.
func mustExport(t *testing.T, e *PrometheusExporter, samples []*Sample) {
	t.Helper()
	if err := e.Export(context.Background(), samples); err != nil {
		t.Fatalf("Export: %v", err)
	}
}

// assertNothingDropped checks that no telemetry was counted as discarded.
func assertNothingDropped(t *testing.T, own *counters) {
	t.Helper()
	for _, reason := range dropReasons {
		if got := testutil.ToFloat64(own.dropped.WithLabelValues(reason)); got != 0 {
			t.Errorf("counted %v telemetry samples dropped as %s, want 0", got, reason)
		}
	}
}

// TestTheCatalogAndTelemetryNeverOverlapOnTheWire checks the catalog has no second path to the endpoint.
func TestTheCatalogAndTelemetryNeverOverlapOnTheWire(t *testing.T) {
	var inFlight, overlaps atomic.Int32
	endpoint := &recorder{refuse: func(int) int {
		if inFlight.Add(1) > 1 {
			overlaps.Add(1)
		}
		time.Sleep(5 * time.Millisecond)
		inFlight.Add(-1)
		return 0
	}}
	server := httptest.NewServer(endpoint.handler(t))
	defer server.Close()

	exporter, err := NewPrometheusExporter(server.URL, 10, 5*time.Millisecond, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()

	const rounds = 10
	var wg sync.WaitGroup
	for producer := 0; producer < 4; producer++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for round := 0; round < rounds; round++ {
				if err := exporter.Export(context.Background(), samplesFrom(producer*10, 10, time.Now())); err != nil {
					t.Errorf("Export: %v", err)
				}
				if err := exporter.Flush(context.Background()); err != nil {
					t.Errorf("Flush: %v", err)
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for round := 0; round < rounds; round++ {
			if err := exporter.SendCatalog(context.Background(), samplesFrom(catalogBase, 30, time.Now())); err != nil {
				t.Errorf("SendCatalog: %v", err)
			}
		}
	}()
	wg.Wait()

	catalogs, telemetry := 0, 0
	for _, request := range endpoint.taken() {
		if carriesCatalog(t, request) {
			catalogs++
		} else {
			telemetry++
		}
	}
	if catalogs == 0 || telemetry == 0 {
		t.Fatalf("%d catalog and %d telemetry requests reached the endpoint, want some of both", catalogs, telemetry)
	}
	if got := overlaps.Load(); got != 0 {
		t.Errorf("%d requests started while another was in flight, want 0", got)
	}
}

// TestAStaleCatalogRowDoesNotCostTheCatalog checks only the rows the endpoint would refuse are left out.
func TestAStaleCatalogRowDoesNotCostTheCatalog(t *testing.T) {
	endpoint := &recorder{}
	server := httptest.NewServer(endpoint.handler(t))
	defer server.Close()
	exporter, err := NewPrometheusExporter(server.URL, 10, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()
	own := privateCounters(exporter)

	at := time.Now()
	if err := exporter.SendCatalog(context.Background(), samplesFrom(catalogBase, 2, at)); err != nil {
		t.Fatalf("SendCatalog: %v", err)
	}

	// The first row is behind its head, the second differs at an instant already taken.
	next := samplesFrom(catalogBase, 4, at)
	next[0].Timestamp = at.Add(-time.Minute)
	next[1].Value++
	var dropped *DroppedError
	if err := exporter.SendCatalog(context.Background(), next); !errors.As(err, &dropped) {
		t.Fatalf("SendCatalog = %v, want a *DroppedError for the rows it left out", err)
	}
	if dropped.Samples != 2 || dropped.Reason != dropSuperseded {
		t.Errorf("SendCatalog reported %d rows dropped as %q, want 2 as %q", dropped.Samples, dropped.Reason, dropSuperseded)
	}

	requests := endpoint.taken()
	if len(requests) != 2 {
		t.Fatalf("the endpoint saw %d requests, want 2", len(requests))
	}
	sent := slices.Sorted(maps.Keys(requests[1].series))
	if want := []string{"1002", "1003"}; !slices.Equal(sent, want) {
		t.Errorf("the second catalog carried series %v, want %v", sent, want)
	}
	if got := testutil.ToFloat64(own.outOfOrder); got != 2 {
		t.Errorf("counted %v out-of-order rows, want 2", got)
	}
	assertNothingDropped(t, own)
}

// A whole emission older than the one before it never reaches the endpoint.
func TestACatalogOlderThanItsHeadIsRefusedWhole(t *testing.T) {
	endpoint := &recorder{}
	server := httptest.NewServer(endpoint.handler(t))
	defer server.Close()
	exporter, err := NewPrometheusExporter(server.URL, 10, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()
	own := privateCounters(exporter)

	at := time.Now()
	if err := exporter.SendCatalog(context.Background(), samplesFrom(catalogBase, 3, at)); err != nil {
		t.Fatalf("SendCatalog: %v", err)
	}

	older := samplesFrom(catalogBase, 3, at.Add(-time.Minute))
	var dropped *DroppedError
	if err := exporter.SendCatalog(context.Background(), older); !errors.As(err, &dropped) {
		t.Fatalf("SendCatalog = %v, want a *DroppedError for the older catalog", err)
	}
	if dropped.Samples != len(older) || dropped.Reason != dropSuperseded {
		t.Errorf("SendCatalog reported %d rows dropped as %q, want %d as %q", dropped.Samples, dropped.Reason, len(older), dropSuperseded)
	}
	if requests := endpoint.taken(); len(requests) != 1 {
		t.Errorf("the endpoint saw %d requests, want only the newer catalog's", len(requests))
	}
	if got := testutil.ToFloat64(own.outOfOrder); got != float64(len(older)) {
		t.Errorf("counted %v out-of-order rows, want %d", got, len(older))
	}
	assertNothingDropped(t, own)

	// The refusal leaves the head where it was: a newer catalog still goes out.
	if err := exporter.SendCatalog(context.Background(), samplesFrom(catalogBase, 3, at.Add(time.Minute))); err != nil {
		t.Errorf("SendCatalog after the refusal: %v", err)
	}
}

// TestARefusedCatalogCostsNoTelemetry checks a refusal stays with the catalog's caller.
func TestARefusedCatalogCostsNoTelemetry(t *testing.T) {
	for _, status := range []int{http.StatusServiceUnavailable, http.StatusBadRequest} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			exporter, endpoint := newHeldExporter(t)
			own := privateCounters(exporter)
			at := time.Now()

			// The catalog is on the wire with a telemetry batch and a Flush behind it.
			answer := startCatalog(context.Background(), exporter, samplesFrom(catalogBase, 5, at))
			if !carriesCatalog(t, endpoint.waitRequest(t)) {
				t.Fatal("the first request was not the catalog")
			}
			mustExport(t, exporter, samplesFrom(0, 10, at))
			flushed := startFlush(exporter)
			waitQueued(t, exporter, (*pending).isBarrier, "the Flush barrier")

			endpoint.answer(t, status)
			var refused *RemoteWriteError
			if err := receive(t, answer, "SendCatalog"); !errors.As(err, &refused) || refused.StatusCode != status {
				t.Errorf("SendCatalog = %v, want the endpoint's %d", err, status)
			}

			// The next request is the telemetry, whole, and not the catalog again.
			request := endpoint.waitRequest(t)
			if carriesCatalog(t, request) || request.samples != 10 {
				t.Errorf("the next request carried series %v, want the 10 queued readings", request.series)
			}
			if got := exporter.BufferedSamples(); got != 10 {
				t.Errorf("%d samples are undelivered, want 10", got)
			}
			endpoint.answer(t, 0)
			if err := receive(t, flushed, "Flush"); err != nil {
				t.Errorf("Flush = %v, want nil: all of its samples were delivered", err)
			}

			// Another pass of the sender finds nothing left of the catalog.
			select {
			case err := <-startFlush(exporter):
				if err != nil {
					t.Errorf("second Flush = %v, want nil", err)
				}
			case <-endpoint.arrived:
				t.Fatal("a third request reached the endpoint: the refused catalog was sent again")
			case <-time.After(10 * time.Second):
				t.Fatal("timed out waiting for the second Flush")
			}
			if got := len(endpoint.taken()); got != 2 {
				t.Errorf("the endpoint saw %d requests, want 2", got)
			}
			assertNothingDropped(t, own)
			if got := testutil.ToFloat64(own.exports.WithLabelValues(exportError)); got != 0 {
				t.Errorf("counted %v failed exports, want 0", got)
			}
			if got := testutil.ToFloat64(own.exports.WithLabelValues(exportSuccess)); got != 1 {
				t.Errorf("counted %v successful exports, want 1 for the telemetry", got)
			}
		})
	}
}

// TestACatalogIsNeverReportedDeliveredAsABarrier checks nil waits for the endpoint's last answer.
func TestACatalogIsNeverReportedDeliveredAsABarrier(t *testing.T) {
	exporter, endpoint := newHeldExporter(t)
	answer := startCatalog(context.Background(), exporter, samplesFrom(catalogBase, 25, time.Now()))

	for request := 0; request < 3; request++ {
		endpoint.waitRequest(t)
		select {
		case err := <-answer:
			t.Fatalf("SendCatalog returned %v while request %d of 3 was unanswered", err, request+1)
		case <-time.After(20 * time.Millisecond):
		}
		endpoint.answer(t, 0)
	}
	if err := receive(t, answer, "SendCatalog"); err != nil {
		t.Errorf("SendCatalog = %v, want nil once every row was taken", err)
	}
}

// TestAnOutageReleasesTheCatalogWaiter checks a catalog does not wait out an outage behind telemetry.
func TestAnOutageReleasesTheCatalogWaiter(t *testing.T) {
	exporter, endpoint := newHeldExporter(t)
	own := privateCounters(exporter)
	at := time.Now()

	mustExport(t, exporter, samplesFrom(0, 10, at))
	endpoint.waitRequest(t)
	answer := startCatalog(context.Background(), exporter, samplesFrom(catalogBase, 5, at))
	waitQueued(t, exporter, isCatalog, "the catalog")
	endpoint.answer(t, http.StatusServiceUnavailable)

	var refused *RemoteWriteError
	if err := receive(t, answer, "SendCatalog"); !errors.As(err, &refused) || refused.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("SendCatalog = %v, want the refusal of the batch ahead of it", err)
	}
	if got := exporter.BufferedSamples(); got != 10 {
		t.Errorf("%d samples are queued for retry, want 10", got)
	}
	// The sender may already be retrying the telemetry; the catalog is not sent.
	for _, request := range endpoint.taken() {
		if carriesCatalog(t, request) {
			t.Error("the catalog reached the endpoint past the refused batch ahead of it")
		}
	}
	assertNothingDropped(t, own)
}

// TestACancelledCatalogLeavesTheQueue checks a caller that gives up holds nothing up.
func TestACancelledCatalogLeavesTheQueue(t *testing.T) {
	t.Run("queued", func(t *testing.T) {
		exporter, endpoint := newHeldExporter(t)
		at := time.Now()
		mustExport(t, exporter, samplesFrom(0, 10, at))
		endpoint.waitRequest(t)

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		answer := startCatalog(ctx, exporter, samplesFrom(catalogBase, 5, at))
		waitQueued(t, exporter, isCatalog, "the catalog")
		cancel()
		if err := receive(t, answer, "SendCatalog"); !errors.Is(err, context.Canceled) {
			t.Errorf("SendCatalog = %v, want context.Canceled", err)
		}
		if got := queuedEntries(exporter, isCatalog); got != 0 {
			t.Errorf("%d catalogs are queued after the cancel, want 0", got)
		}

		endpoint.answer(t, 0)
		assertTelemetryIsNext(t, exporter, endpoint)
	})

	t.Run("on the wire", func(t *testing.T) {
		exporter, endpoint := newHeldExporter(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		answer := startCatalog(ctx, exporter, samplesFrom(catalogBase, 5, time.Now()))
		endpoint.waitRequest(t)
		cancel()
		if err := receive(t, answer, "SendCatalog"); !errors.Is(err, context.Canceled) {
			t.Errorf("SendCatalog = %v, want context.Canceled", err)
		}

		endpoint.answer(t, 0)
		assertTelemetryIsNext(t, exporter, endpoint)
	})
}

// assertTelemetryIsNext exports a batch and checks that the next request carries it and is delivered.
func assertTelemetryIsNext(t *testing.T, e *PrometheusExporter, endpoint *heldEndpoint) {
	t.Helper()
	mustExport(t, e, samplesFrom(100, 10, time.Now()))
	if request := endpoint.waitRequest(t); carriesCatalog(t, request) || request.samples != 10 {
		t.Errorf("the next request carried series %v, want the 10 new readings", request.series)
	}
	endpoint.answer(t, 0)
	if err := receive(t, startFlush(e), "Flush"); err != nil {
		t.Errorf("Flush = %v, want nil", err)
	}
}

// TestSendCatalogAfterCloseIsRefused checks a catalog is not queued where no sender is left to take it.
func TestSendCatalogAfterCloseIsRefused(t *testing.T) {
	exporter, _ := newHeldExporter(t)
	if err := exporter.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), eventLimit)
	defer cancel()
	var refused *ClosedError
	if err := exporter.SendCatalog(ctx, samplesFrom(catalogBase, 5, time.Now())); !errors.As(err, &refused) {
		t.Fatalf("SendCatalog after Close = %v, want a *ClosedError", err)
	}
	if refused.Samples != 5 {
		t.Errorf("ClosedError named %d samples, want 5", refused.Samples)
	}
}

// TestShutdownFinishesACatalogWithNoTelemetryQueued checks giveUp leaves no waiter unanswered.
func TestShutdownFinishesACatalogWithNoTelemetryQueued(t *testing.T) {
	// giveUpOn queues entries without waking the sender, then gives up on them.
	giveUpOn := func(t *testing.T, entries ...*pending) (*PrometheusExporter, *counters) {
		t.Helper()
		exporter, _ := newHeldExporter(t)
		own := privateCounters(exporter)
		exporter.queueMu.Lock()
		for _, entry := range entries {
			exporter.queue = append(exporter.queue, entry)
			exporter.queued += len(entry.samples)
		}
		exporter.queueMu.Unlock()
		exporter.giveUp()
		return exporter, own
	}
	assertShutdown := func(t *testing.T, err error, samples int) {
		t.Helper()
		var dropped *DroppedError
		if !errors.As(err, &dropped) || dropped.Samples != samples || dropped.Reason != dropShutdown {
			t.Errorf("the waiter was told %v, want %d samples dropped as %s", err, samples, dropShutdown)
		}
	}
	at := time.Now()

	t.Run("a lone catalog", func(t *testing.T) {
		done := make(chan error, 1)
		exporter, own := giveUpOn(t, &pending{catalog: samplesFrom(catalogBase, 5, at), done: done})
		assertShutdown(t, receive(t, done, "the catalog's answer"), 5)
		assertNothingDropped(t, own)
		if err := exporter.Close(); err != nil {
			t.Errorf("Close = %v, want nil: no telemetry was lost", err)
		}
	})

	t.Run("a lone barrier", func(t *testing.T) {
		done := make(chan error, 1)
		giveUpOn(t, &pending{done: done})
		if err := receive(t, done, "the barrier's answer"); err != nil {
			t.Errorf("the Flush was told %v, want nil: nothing was queued ahead of it", err)
		}
	})

	t.Run("with telemetry", func(t *testing.T) {
		catalog, barrier := make(chan error, 1), make(chan error, 1)
		giveUpOn(t,
			&pending{samples: samplesFrom(0, 3, at)},
			&pending{catalog: samplesFrom(catalogBase, 5, at), done: catalog},
			&pending{done: barrier})
		assertShutdown(t, receive(t, catalog, "the catalog's answer"), 5)
		assertShutdown(t, receive(t, barrier, "the barrier's answer"), 3)
	})
}

// TestAFullQueueKeepsTheCatalogWaiter checks the depth and age bounds see telemetry only.
func TestAFullQueueKeepsTheCatalogWaiter(t *testing.T) {
	exporter, _ := newHeldExporter(t)
	own := privateCounters(exporter)
	at := time.Now()
	const bound, excess = 20, 7
	done := make(chan error, 1)

	exporter.queueMu.Lock()
	exporter.maxBufferSize = bound
	// Older than the age horizon as well, which a catalog is not held to.
	exporter.queue = append(exporter.queue,
		&pending{catalog: samplesFrom(catalogBase, 5, at.Add(-time.Hour)), done: done})
	for i := 0; i < bound+excess; i++ {
		exporter.queue = append(exporter.queue, &pending{samples: samplesFrom(i, 1, at)})
		exporter.queued++
	}
	exporter.boundQueueLocked()
	queued := exporter.queued
	exporter.queueMu.Unlock()

	if got := queuedEntries(exporter, isCatalog); got != 1 {
		t.Errorf("%d catalogs are queued after depth eviction, want 1", got)
	}
	if queued != bound {
		t.Errorf("%d samples are queued, want the bound of %d", queued, bound)
	}
	if got := testutil.ToFloat64(own.dropped.WithLabelValues(dropDepth)); got != excess {
		t.Errorf("counted %v samples dropped for depth, want the %d readings over the bound", got, excess)
	}
	if got := testutil.ToFloat64(own.dropped.WithLabelValues(dropAged)); got != 0 {
		t.Errorf("counted %v samples dropped for age, want 0", got)
	}
	select {
	case err := <-done:
		t.Errorf("depth eviction answered the catalog's waiter with %v", err)
	default:
	}
}

// TestASecondConcurrentCatalogIsRefused checks one catalog at most is held outside the sample bound.
func TestASecondConcurrentCatalogIsRefused(t *testing.T) {
	exporter, endpoint := newHeldExporter(t)
	at := time.Now()
	assertBusy := func(when string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), eventLimit)
		defer cancel()
		var busy *CatalogBusyError
		if err := exporter.SendCatalog(ctx, samplesFrom(catalogBase, 5, at)); !errors.As(err, &busy) {
			t.Errorf("SendCatalog while another is %s = %v, want a *CatalogBusyError", when, err)
		}
	}

	mustExport(t, exporter, samplesFrom(0, 10, at))
	endpoint.waitRequest(t)
	first := startCatalog(context.Background(), exporter, samplesFrom(catalogBase, 5, at))
	waitQueued(t, exporter, isCatalog, "the catalog")
	assertBusy("queued")

	endpoint.answer(t, 0)
	endpoint.waitRequest(t)
	assertBusy("on the wire")

	endpoint.answer(t, 0)
	if err := receive(t, first, "the first SendCatalog"); err != nil {
		t.Errorf("the first SendCatalog = %v, want nil", err)
	}

	next := startCatalog(context.Background(), exporter, samplesFrom(catalogBase, 5, at.Add(time.Second)))
	endpoint.waitRequest(t)
	endpoint.answer(t, 0)
	if err := receive(t, next, "the next SendCatalog"); err != nil {
		t.Errorf("SendCatalog after the first ended = %v, want nil", err)
	}
}

// TestCatalogSeriesDoNotFillTheTelemetryOrderingCheck checks the two head sets are separate.
func TestCatalogSeriesDoNotFillTheTelemetryOrderingCheck(t *testing.T) {
	endpoint := &recorder{}
	server := httptest.NewServer(endpoint.handler(t))
	defer server.Close()
	exporter, err := NewPrometheusExporter(server.URL, 10, time.Hour, nil)
	if err != nil {
		t.Fatalf("NewPrometheusExporter: %v", err)
	}
	defer func() { _ = exporter.Close() }()

	at := time.Now()
	mustExport(t, exporter, samplesFrom(0, 10, at))
	if err := exporter.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if err := exporter.SendCatalog(context.Background(), samplesFrom(catalogBase, 50, at)); err != nil {
		t.Fatalf("SendCatalog: %v", err)
	}

	exporter.sentMu.Lock()
	defer exporter.sentMu.Unlock()
	if got := len(exporter.lastSent); got != 10 {
		t.Errorf("the telemetry check tracks %d series, want its own 10", got)
	}
	if got := len(exporter.catalogSent); got != 50 {
		t.Errorf("the catalog check tracks %d series, want its 50 rows", got)
	}
}
