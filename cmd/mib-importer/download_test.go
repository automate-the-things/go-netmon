package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeSupportList writes a support list naming the given MIBs.
func writeSupportList(t *testing.T, mibs ...string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "supportlist.html")
	html := "<ul><li>" + strings.Join(mibs, "</li><li>") + "</li></ul>"
	if err := os.WriteFile(path, []byte(html), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDownloadRejectsConcurrencyBelowOne(t *testing.T) {
	savedArgs := os.Args
	t.Cleanup(func() { os.Args = savedArgs })

	for _, concurrency := range []string{"0", "-3"} {
		os.Args = []string{
			"mib-importer", "download", "--device", "test", "--no-progress",
			"--support-list", writeSupportList(t, "IF-MIB"), "--base-url", "http://127.0.0.1:0",
			"--output", t.TempDir(), "--concurrency", concurrency,
		}

		done := make(chan error, 1)
		go func() { done <- run() }()
		select {
		case err := <-done:
			if err == nil || !strings.Contains(err.Error(), "--concurrency") {
				t.Errorf("--concurrency %s: error = %v, want one naming the flag", concurrency, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("--concurrency %s: the command hangs", concurrency)
		}
	}
}
