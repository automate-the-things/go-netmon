package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	ws "github.com/jeremyhahn/go-netmon/internal/webui/websocket"
)

// lockedBuffer is a log sink that several goroutines write to.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// captureServerLog collects the standard log's lines for the length of a test.
func captureServerLog(t *testing.T) *lockedBuffer {
	t.Helper()
	logs := &lockedBuffer{}
	previous := log.Writer()
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(previous) })
	return logs
}

// serveWithQuery serves with one subscribed client whose query is query. The
// returned channel gets the result of Serve.
func serveWithQuery(ctx context.Context, t *testing.T, s *Server, query ws.QueryFunc) (net.Listener, <-chan error) {
	t.Helper()
	s.hub = ws.NewHub(query, nil, ws.WithStreamInterval(time.Millisecond))
	s.hub.Subscribe(ws.NewClient(s.hub, nil), "up")

	listener, err := s.Listen(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- s.Serve(ctx, listener) }()
	return listener, serveErr
}

// TestServeEndsTheHubBeforeItReturns stops the server while the hub runs a
// query. The hub logs, so Serve must not return before the hub has ended:
// its caller closes the log file next.
func TestServeEndsTheHubBeforeItReturns(t *testing.T) {
	for name, stop := range map[string]func(context.CancelFunc, net.Listener){
		"canceled":           func(cancel context.CancelFunc, _ net.Listener) { cancel() },
		"the listener fails": func(_ context.CancelFunc, listener net.Listener) { _ = listener.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			logs := captureServerLog(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			var once sync.Once
			var ended atomic.Bool
			started := make(chan struct{})
			listener, serveErr := serveWithQuery(ctx, t, newTestServer(t),
				func(ctx context.Context, _ string) ([]ws.MetricValue, error) {
					once.Do(func() { close(started) })
					<-ctx.Done()
					time.Sleep(100 * time.Millisecond)
					ended.Store(true)
					return nil, ctx.Err()
				})

			<-started
			stop(cancel, listener)

			select {
			case <-serveErr:
			case <-time.After(10 * time.Second):
				t.Fatal("Serve did not return")
			}
			if !ended.Load() {
				t.Error("Serve returned while the hub was still running a query")
			}
			if !strings.Contains(logs.String(), "Hub shutting down") {
				t.Errorf("Serve returned before the hub had ended; log:\n%s", logs)
			}
		})
	}
}

// TestServeGivesUpOnAQueryThatIgnoresItsContext bounds the wait: a query that
// never ends must not keep the process from ending, and the log says so.
func TestServeGivesUpOnAQueryThatIgnoresItsContext(t *testing.T) {
	logs := captureServerLog(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var once sync.Once
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)

	s := newTestServer(t)
	s.shutdownTimeout = 50 * time.Millisecond
	_, serveErr := serveWithQuery(ctx, t, s, func(context.Context, string) ([]ws.MetricValue, error) {
		once.Do(func() { close(started) })
		<-release
		return nil, nil
	})

	<-started
	cancel()

	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("Serve = %v, want http.ErrServerClosed", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Serve waits without end for a query that ignores its context")
	}
	if !strings.Contains(logs.String(), "background work still running after 50ms") {
		t.Errorf("the log does not say that the wait ran out:\n%s", logs)
	}
}

// TestServeEndsACatalogRefreshBeforeItReturns covers the refresh a MIB import
// leaves running after its response: Serve ends it, and none starts later.
func TestServeEndsACatalogRefreshBeforeItReturns(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var reads atomic.Int32
	var ended atomic.Bool
	started := make(chan struct{})
	s := newTestServer(t)
	s.catalog = newCatalogCache(func(ctx context.Context) metricCatalogResult {
		if reads.Add(1) == 1 {
			close(started)
			select {
			case <-ctx.Done():
			case <-time.After(10 * time.Second):
			}
			time.Sleep(100 * time.Millisecond)
			ended.Store(true)
		}
		return metricCatalogResult{}
	})

	listener, err := s.Listen(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- s.Serve(ctx, listener) }()
	go s.RefreshCatalog(context.Background())

	<-started
	cancel()
	<-serveErr

	if !ended.Load() {
		t.Error("Serve returned while a catalog refresh was still running")
	}
	s.RefreshCatalog(context.Background())
	if n := reads.Load(); n != 1 {
		t.Errorf("the catalog was read %d times, want no read after the shutdown", n)
	}
}

// TestServeReturnsOnlyAfterRequestsAreDrained cancels the context while a
// request is running. Serve must not return before that request is answered,
// because its caller closes the storage the handler is still reading.
func TestServeReturnsOnlyAfterRequestsAreDrained(t *testing.T) {
	s := newTestServer(t)

	started := make(chan struct{})
	storageErr := make(chan error, 1)
	s.router.HandleFunc("/slow", func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		time.Sleep(time.Second)
		_, err := s.storage.ListDevices(context.Background())
		storageErr <- err
		_, _ = io.WriteString(w, "complete")
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	listener, err := s.Listen(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- s.Serve(ctx, listener) }()

	type answer struct {
		body string
		err  error
	}
	answered := make(chan answer, 1)
	go func() {
		resp, getErr := http.Get("http://" + listener.Addr().String() + "/slow")
		if getErr != nil {
			answered <- answer{err: getErr}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		body, readErr := io.ReadAll(resp.Body)
		answered <- answer{body: string(body), err: readErr}
	}()

	<-started
	cancel()

	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("Serve = %v, want http.ErrServerClosed", err)
	}

	// The handler has finished by the time Serve returns, not some time later.
	select {
	case err := <-storageErr:
		if err != nil {
			t.Errorf("the handler could not read storage during shutdown: %v", err)
		}
	default:
		t.Fatal("Serve returned while a request was still running")
	}

	got := <-answered
	if got.err != nil {
		t.Fatalf("the request running at shutdown was cut off: %v", got.err)
	}
	if got.body != "complete" {
		t.Errorf("body = %q, want the whole response", got.body)
	}
}

// TestServeReportsAListenerThatFails keeps a serve failure from waiting for a
// shutdown nobody asked for.
func TestServeReportsAListenerThatFails(t *testing.T) {
	s := newTestServer(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	listener, err := s.Listen(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	if err := listener.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- s.Serve(ctx, listener) }()

	select {
	case err := <-serveErr:
		if err == nil || errors.Is(err, http.ErrServerClosed) {
			t.Errorf("Serve = %v, want the listener's failure", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Serve did not return after its listener failed")
	}
}
