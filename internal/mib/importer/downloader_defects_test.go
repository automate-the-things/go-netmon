package importer

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestDownloadAllRejectsConcurrencyBelowOne: a semaphore of size 0 or less
// admits nobody, so the download would wait until its context ended.
func TestDownloadAllRejectsConcurrencyBelowOne(t *testing.T) {
	for _, concurrency := range []int{0, -1} {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		outputDir := filepath.Join(t.TempDir(), "out")

		stats, err := NewDownloader("http://127.0.0.1:0", time.Second).DownloadAll(ctx, []string{"IF-MIB"},
			&DownloadOptions{OutputDir: outputDir, MaxConcurrency: concurrency})
		ctxErr := ctx.Err()
		cancel()

		if err == nil {
			t.Fatalf("concurrency %d was accepted: %v", concurrency, stats)
		}
		if ctxErr != nil || errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("concurrency %d blocked until the context ended: %v", concurrency, err)
		}
		if !strings.Contains(err.Error(), "concurrency") {
			t.Errorf("error %q does not name the concurrency", err)
		}
		if _, statErr := os.Stat(outputDir); !os.IsNotExist(statErr) {
			t.Errorf("a refused download created its output directory (stat: %v)", statErr)
		}
	}
}

// downloadGoroutines counts the live goroutines DownloadAll started: its
// workers and its progress report. Counting by stack keeps idle HTTP
// connections and other tests out of the number.
func downloadGoroutines() int {
	buf := make([]byte, 1<<20)
	count := 0
	for _, stack := range strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
		if strings.Contains(stack, "DownloadAll.func") || strings.Contains(stack, "(*progressCounts).report") {
			count++
		}
	}
	return count
}

// TestDownloadAllEndsItsProgressGoroutine cancels the download before it
// starts: with MIBs left over, only DownloadAll's stop call ends the progress
// report, which otherwise ends by itself at its next tick.
func TestDownloadAllEndsItsProgressGoroutine(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	before := downloadGoroutines()
	if _, err := NewDownloader("http://127.0.0.1:0", time.Second).DownloadAll(ctx, []string{"IF-MIB"},
		&DownloadOptions{OutputDir: t.TempDir(), MaxConcurrency: 1, ProgressUpdates: true}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}

	// A goroutine that has called Done can still be listed while it exits, so
	// the count gets time to settle.
	deadline := time.Now().Add(3 * time.Second)
	after := downloadGoroutines()
	for after > before && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
		after = downloadGoroutines()
	}
	if after > before {
		t.Errorf("DownloadAll left %d goroutine(s) running", after-before)
	}
}

// TestDownloadAllCanceledReportsWhatFinished cancels with one file downloaded,
// two requests in flight and one MIB still waiting for a slot.
func TestDownloadAllCanceledReportsWhatFinished(t *testing.T) {
	started := make(chan struct{}, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/FAST-MIB.my" {
			_, _ = w.Write([]byte("content"))
			return
		}
		started <- struct{}{}
		<-r.Context().Done()
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-started
		<-started
		cancel()
	}()

	stats, err := NewDownloader(server.URL, 30*time.Second).DownloadAll(ctx,
		[]string{"FAST-MIB", "SLOW-ONE-MIB", "SLOW-TWO-MIB", "WAITING-MIB"},
		&DownloadOptions{OutputDir: t.TempDir(), MaxConcurrency: 2})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if stats.TotalMIBs != 4 || stats.Downloaded != 1 || stats.Failed != 2 || len(stats.FailedMIBs) != 2 {
		t.Errorf("stats = %v with failures %v, want 1 downloaded and 2 failed of 4", stats, stats.FailedMIBs)
	}
	if stats.Duration <= 0 {
		t.Error("no duration was recorded")
	}
}

// TestDownloadAllTellsAFailureFromAMissingMIB: only the server's 404 means the
// MIB is missing, not a URL or port that happens to contain those digits.
func TestDownloadAllTellsAFailureFromAMissingMIB(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "GONE") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		panic(http.ErrAbortHandler) // drops the connection
	}))
	defer server.Close()

	stats, err := NewDownloader(server.URL+"/404", 5*time.Second).DownloadAll(context.Background(),
		[]string{"BROKEN-MIB", "GONE-MIB"}, &DownloadOptions{OutputDir: t.TempDir(), MaxConcurrency: 1})
	if err != nil {
		t.Fatalf("DownloadAll: %v", err)
	}
	if stats.Failed != 1 || len(stats.FailedMIBs) != 1 || !strings.HasPrefix(stats.FailedMIBs[0], "BROKEN-MIB") {
		t.Errorf("failed MIBs = %v, want BROKEN-MIB", stats.FailedMIBs)
	}
	if stats.NotFound != 1 || len(stats.NotFoundMIBs) != 1 || stats.NotFoundMIBs[0] != "GONE-MIB" {
		t.Errorf("not found MIBs = %v, want GONE-MIB", stats.NotFoundMIBs)
	}
}
