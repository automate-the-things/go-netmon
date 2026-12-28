package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// TestDeviceStatusFailureLogLines checks the level of a status failure, and
// that the poller's response body stays out of the log.
func TestDeviceStatusFailureLogLines(t *testing.T) {
	const body = "echoed-request"
	refused := &url.Error{Op: "Get", URL: "http://poller", Err: errors.New("connection refused")}

	tests := []struct {
		name   string
		err    error
		status int
		want   []string
	}{
		{
			"not registered",
			&DeviceNotPolledError{Device: "core-01", Err: errors.New("HTTP 404: " + body)},
			http.StatusNotFound, []string{"level=WARN", "core-01"},
		},
		{
			"refused by the poller",
			&PollerUnavailableError{Device: "core-01", Err: errors.New("HTTP 500: " + body)},
			http.StatusServiceUnavailable, []string{"level=ERROR", "core-01"},
		},
		{
			"unreachable",
			&PollerUnavailableError{Device: "core-01", Err: fmt.Errorf("request failed: %w", refused)},
			http.StatusServiceUnavailable, []string{"level=ERROR", "core-01", "connection refused"},
		},
		{
			"timed out",
			&PollerUnavailableError{Device: "core-01", Err: context.DeadlineExceeded},
			http.StatusServiceUnavailable, []string{"level=ERROR", "core-01", "deadline exceeded"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logged := &lockedBuffer{}
			previous, writer, flags := slog.Default(), log.Writer(), log.Flags()
			t.Cleanup(func() {
				slog.SetDefault(previous)
				log.SetOutput(writer)
				log.SetFlags(flags)
			})
			slog.SetDefault(slog.New(slog.NewTextHandler(logged, nil)))

			rec := httptest.NewRecorder()
			writeDeviceStatusError(rec, tt.err)

			if rec.Code != tt.status {
				t.Errorf("status = %d, want %d", rec.Code, tt.status)
			}
			got := logged.String()
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("the log misses %q: %s", want, got)
				}
			}
			if strings.Contains(got, body) {
				t.Errorf("the log holds the response body: %s", got)
			}
		})
	}
}
