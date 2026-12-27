package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"
)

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
