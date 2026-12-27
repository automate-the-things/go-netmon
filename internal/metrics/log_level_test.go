package metrics

import (
	"context"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// captureAt makes a text logger at level the process default for the test.
func captureAt(t *testing.T, level slog.Level) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	previous, writer, flags := slog.Default(), log.Writer(), log.Flags()
	t.Cleanup(func() {
		slog.SetDefault(previous)
		log.SetOutput(writer)
		log.SetFlags(flags)
	})
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: level})))
	return buf
}

// TestExporterLinesFollowTheLevel checks the level of each write outcome, and
// that a refusal is logged without the endpoint's response body or a password.
func TestExporterLinesFollowTheLevel(t *testing.T) {
	const (
		body     = "echoed-request"
		password = "url-password"
		flushed  = "Flushed metrics"
		failed   = "Metrics flush failed"
		discard  = "Discarding samples the endpoint refused for good"
	)
	tests := []struct {
		name   string
		status int
		level  slog.Level
		want   string
		absent string
	}{
		{"a flush is silent at info", http.StatusOK, slog.LevelInfo, "", flushed},
		{"a flush shows at debug", http.StatusOK, slog.LevelDebug, "level=DEBUG msg=\"" + flushed, failed},
		{"a send that is retried shows at warn", http.StatusServiceUnavailable, slog.LevelWarn, "level=WARN msg=\"" + failed, discard},
		{"a send that is retried is silent at error", http.StatusServiceUnavailable, slog.LevelError, "", failed},
		{"a send that loses samples shows at error", http.StatusBadRequest, slog.LevelError, "level=ERROR msg=\"" + discard, failed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				if tt.status != http.StatusOK {
					_, _ = io.WriteString(w, body)
				}
			}))
			defer server.Close()
			logged := captureAt(t, tt.level)

			endpoint := strings.Replace(server.URL, "http://", "http://user:"+password+"@", 1)
			exporter, err := NewPrometheusExporter(endpoint, 1000, time.Hour, nil)
			if err != nil {
				t.Fatalf("NewPrometheusExporter: %v", err)
			}
			sample := &Sample{Name: "test_metric", Value: 1, Timestamp: time.Now()}
			if err := exporter.Export(context.Background(), []*Sample{sample}); err != nil {
				t.Fatalf("Export: %v", err)
			}
			// Close ends the sender, so every line is written when it returns.
			// The refusals make it fail; the lines are what is under test.
			_ = exporter.Close()

			got := logged.String()
			if !strings.Contains(got, tt.want) {
				t.Errorf("the log misses %q:\n%s", tt.want, got)
			}
			if strings.Contains(got, tt.absent) {
				t.Errorf("the log holds %q:\n%s", tt.absent, got)
			}
			for _, secret := range []string{body, password} {
				if strings.Contains(got, secret) {
					t.Errorf("the log holds %q:\n%s", secret, got)
				}
			}
		})
	}
}

// TestLoggedErrorHidesTheURLPassword checks the errors that name the endpoint
// before it has answered.
func TestLoggedErrorHidesTheURLPassword(t *testing.T) {
	const endpoint = "http://user:url-password@prometheus:9090/api/v1/write"
	for _, err := range []error{
		&SendError{URL: endpoint, Cause: context.DeadlineExceeded},
		&RequestError{URL: endpoint, Cause: context.Canceled},
		&RequestError{URL: "http://user:url-password@bad host", Cause: context.Canceled},
	} {
		if got := loggedError(err); strings.Contains(got, "url-password") {
			t.Errorf("loggedError(%T) = %q, holds the password", err, got)
		}
	}
}
