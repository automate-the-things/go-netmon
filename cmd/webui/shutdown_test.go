//go:build !fips

package main

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	ws "github.com/jeremyhahn/go-netmon/internal/webui/websocket"
)

// lingeringTransport takes a while to give up a request that is canceled, as a
// slow network does.
type lingeringTransport struct{ next http.RoundTripper }

func (l lingeringTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := l.next.RoundTrip(req)
	if req.Context().Err() != nil {
		time.Sleep(300 * time.Millisecond)
	}
	return resp, err
}

// TestLingeringMainHelper is the web UI with canceled requests that linger.
func TestLingeringMainHelper(t *testing.T) {
	if os.Getenv(mainHelperEnv) == "" {
		t.Skip("runs only as a child process")
	}
	http.DefaultTransport = lingeringTransport{next: http.DefaultTransport}
	main()
}

// TestTheHubEndsBeforeTheLogFileCloses ends the process while the hub runs a
// query for a subscribed browser. The live connections have no handshake in a
// FIPS build; internal/webui/api covers the same shutdown there.
func TestTheHubEndsBeforeTheLogFileCloses(t *testing.T) {
	var once sync.Once
	querying := make(chan struct{})
	prometheus := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("query") != "up" {
			http.NotFound(w, r)
			return
		}
		once.Do(func() { close(querying) })
		<-r.Context().Done()
	})

	out := serveProcess(t, "TestLingeringMainHelper", prometheus, "info", filepath.Join(t.TempDir(), "webui.log"),
		func(address string) {
			conn, resp, err := websocket.DefaultDialer.Dial("ws://"+address+"/ws", nil)
			require.NoError(t, err)
			_ = resp.Body.Close()
			t.Cleanup(func() { _ = conn.Close() })
			require.NoError(t, conn.WriteJSON(ws.ClientMessage{Type: ws.MessageTypeSubscribe, Queries: []string{"up"}}))

			select {
			case <-querying:
			case <-time.After(runDeadline):
				t.Fatal("the hub did not run the subscribed query")
			}
		})

	records := parseLog(t, out.logFile)
	require.NotEmpty(t, records, "the log file is empty")
	assert.Equal(t, "Shutdown complete", records[len(records)-1].Msg)
	assert.True(t, slices.ContainsFunc(records, func(r logRecord) bool { return r.Msg == "Hub shutting down" }),
		"the hub's last line is not in the log file:\n%s", out.logFile)
}
