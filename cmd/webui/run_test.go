package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/logging"
	"github.com/jeremyhahn/go-netmon/internal/sdnotify"
)

// runDeadline bounds every wait on the process under test.
const runDeadline = 30 * time.Second

const validConfig = `
prometheus:
  remote_write_url: "http://127.0.0.1:1/api/v1/write"
`

// syncBuffer is a log sink that several goroutines write to.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func captureLog(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	previous, flags, logger := log.Writer(), log.Flags(), slog.Default()
	log.SetOutput(buf)
	t.Cleanup(func() {
		// A test that starts run also replaces the default logger.
		slog.SetDefault(logger)
		slog.SetLogLoggerLevel(slog.LevelInfo)
		log.SetOutput(previous)
		log.SetFlags(flags)
	})
	return buf
}

// startRun loads the configuration and starts run with it, as main does, but
// with the log lines in logs.
func startRun(ctx context.Context, t *testing.T, logs io.Writer, notifier *sdnotify.Notifier) <-chan error {
	t.Helper()
	cfg, err := loadConfig(addressOverrides())
	require.NoError(t, err)
	logger, err := logging.NewWithWriter(cfg.Logging, logs)
	require.NoError(t, err)
	logging.SetDefault(logger)

	done := make(chan error, 1)
	go func() { done <- run(ctx, cfg, logger, notifier, time.Now()) }()
	return done
}

// writeConfig makes content the configuration file the process loads.
func writeConfig(t *testing.T, content string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	t.Setenv(config.ConfigPathEnvVar, path)
}

// useAddresses points the process at a listen address and one upstream that
// stands in for both Prometheus and the poller.
func useAddresses(t *testing.T, listen, upstream string) {
	t.Helper()
	t.Setenv("NETMON_WEBUI_LISTEN_ADDRESS", listen)
	t.Setenv("NETMON_WEBUI_PROMETHEUS_URL", upstream)
	t.Setenv("NETMON_WEBUI_POLLER_URL", upstream)
}

// useTempStores moves every store the process opens under a test directory.
func useTempStores(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	for flagValue, name := range map[*string]string{
		dbPath: "webui", mibStoragePath: "mibs", mibCatalogPath: "mib.db",
	} {
		previous := *flagValue
		*flagValue = filepath.Join(dir, name)
		t.Cleanup(func() { *flagValue = previous })
	}
}

var socketSeq atomic.Int64

// manager is the service manager's end of the notification socket.
type manager struct {
	conn     *net.UnixConn
	notifier *sdnotify.Notifier
}

func newManager(t *testing.T) *manager {
	t.Helper()
	// An abstract name, because a test directory can exceed the length a
	// socket path may have.
	name := fmt.Sprintf("@go-netmon-webui-test-%d-%d", os.Getpid(), socketSeq.Add(1))
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: name, Net: "unixgram"})
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	notifier, err := sdnotify.Dial(name)
	require.NoError(t, err)
	t.Cleanup(func() { _ = notifier.Close() })
	return &manager{conn: conn, notifier: notifier}
}

// next returns the next state the process sent, or an error after wait.
func (m *manager) next(wait time.Duration) (string, error) {
	if err := m.conn.SetReadDeadline(time.Now().Add(wait)); err != nil {
		return "", err
	}
	buf := make([]byte, 4096)
	n, err := m.conn.Read(buf)
	return string(buf[:n]), err
}

// servingAddress waits for READY=1 and returns the address reported after it.
func (m *manager) servingAddress(t *testing.T) string {
	t.Helper()
	ready := false
	for {
		state, err := m.next(runDeadline)
		require.NoError(t, err, "the web UI never reported that it is serving")
		if state == "READY=1" {
			ready = true
		}
		if addr, ok := strings.CutPrefix(state, "STATUS=serving on "); ok {
			require.True(t, ready, "the serving status came before READY=1")
			return addr
		}
	}
}

func waitForRun(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(runDeadline):
		t.Fatal("run did not return")
		return nil
	}
}

// TestRunDrainsRequestsBeforeClosingStorage cancels the context while a
// one-second request is running: the response has to complete, and storage may
// close only after the handler is done with it.
func TestRunDrainsRequestsBeforeClosingStorage(t *testing.T) {
	const payload = `{"tables":{},"stats":{"slow":true}}`

	logs := captureLog(t)
	started := make(chan struct{})
	var handlerDone, closedEarly atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/oid-learner/tables" {
			http.NotFound(w, r)
			return
		}
		close(started)
		time.Sleep(time.Second)
		closedEarly.Store(strings.Contains(logs.String(), "Closing server..."))
		handlerDone.Store(true)
		_, _ = io.WriteString(w, payload)
	}))
	defer upstream.Close()

	writeConfig(t, validConfig)
	useAddresses(t, "127.0.0.1:0", upstream.URL)
	useTempStores(t)
	systemd := newManager(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := startRun(ctx, t, logs, systemd.notifier)
	addr := systemd.servingAddress(t)

	type answer struct {
		status int
		body   string
		err    error
	}
	answered := make(chan answer, 1)
	go func() {
		resp, err := http.Get("http://" + addr + "/api/learned-tables")
		if err != nil {
			answered <- answer{err: err}
			return
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		answered <- answer{resp.StatusCode, string(body), err}
	}()

	select {
	case <-started:
	case <-time.After(runDeadline):
		t.Fatal("the request never reached its handler")
	}
	cancel()

	require.NoError(t, waitForRun(t, done))
	assert.True(t, handlerDone.Load(), "run returned while a request was still running")

	got := <-answered
	require.NoError(t, got.err, "the request running at shutdown was cut off")
	assert.Equal(t, http.StatusOK, got.status)
	assert.Equal(t, payload, got.body)
	assert.False(t, closedEarly.Load(), "storage closed under a running request")
	assert.Contains(t, logs.String(), "Closing server...")
}

// TestRunReportsReadyOnlyOnceTheListenerIsBound gives the process an address it
// cannot bind. A READY=1 sent before the bind would show here every time, where
// connecting after a READY=1 would only race it.
func TestRunReportsReadyOnlyOnceTheListenerIsBound(t *testing.T) {
	logs := captureLog(t)
	upstream := httptest.NewServer(http.NotFoundHandler())
	defer upstream.Close()

	held, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = held.Close() }()

	writeConfig(t, validConfig)
	useAddresses(t, held.Addr().String(), upstream.URL)
	useTempStores(t)
	systemd := newManager(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := startRun(ctx, t, logs, systemd.notifier)

	// Read the states up to the bind, so the sender never blocks on a full
	// queue, then whatever was sent after it.
	binding := "STATUS=binding " + held.Addr().String()
	for {
		state, nextErr := systemd.next(runDeadline)
		require.NoError(t, nextErr, "the web UI never got to binding its address")
		require.NotEqual(t, "READY=1", state, "ready was reported before the listener was bound")
		if state == binding {
			break
		}
	}
	require.Error(t, waitForRun(t, done), "run succeeded on an address already in use")
	for {
		state, nextErr := systemd.next(10 * time.Millisecond)
		if nextErr != nil {
			break
		}
		assert.NotEqual(t, "READY=1", state, "ready was reported although nothing is bound")
	}
}

// TestRunAnswersOnceItIsReady is the other half: after READY=1 the reported
// address answers at the first attempt.
func TestRunAnswersOnceItIsReady(t *testing.T) {
	logs := captureLog(t)
	upstream := httptest.NewServer(http.NotFoundHandler())
	defer upstream.Close()

	writeConfig(t, validConfig)
	useAddresses(t, "127.0.0.1:0", upstream.URL)
	useTempStores(t)
	systemd := newManager(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := startRun(ctx, t, logs, systemd.notifier)

	resp, err := http.Get("http://" + systemd.servingAddress(t) + "/")
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	cancel()
	require.NoError(t, waitForRun(t, done))
}
