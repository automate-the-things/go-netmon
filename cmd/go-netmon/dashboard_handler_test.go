package main

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/mib"
	"github.com/jeremyhahn/go-netmon/internal/mib/loader"
)

// TestHandleGenerate_ModuleFailure checks a module that fails is logged and the
// dashboards of the others are still written.
func TestHandleGenerate_ModuleFailure(t *testing.T) {
	mibLoader, err := loader.New(&config.MIBConfig{
		StoragePath: filepath.Join(t.TempDir(), "storage"),
		Paths:       []string{t.TempDir()},
	})
	if err != nil {
		t.Fatalf("create the loader: %v", err)
	}
	t.Cleanup(func() {
		if err := mibLoader.Close(); err != nil {
			t.Errorf("close the loader: %v", err)
		}
	})
	store := mibLoader.GetStorage()

	// A record without a name fails the dashboard's own validation.
	for _, name := range []string{"GOOD-MIB", ""} {
		if err := store.StoreModule(&mib.ModuleInfo{Name: name}); err != nil {
			t.Fatalf("store module %q: %v", name, err)
		}
	}
	if err := store.StoreOID(&mib.OIDMetadata{
		OID: "1.3.6.1.4.1.1", Name: "good", Module: "GOOD-MIB", Type: "Integer32",
		Access: "read-only", Status: "current", IsScalar: true, Pollable: true,
	}); err != nil {
		t.Fatalf("store the object: %v", err)
	}

	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	outputDir := t.TempDir()
	rec := httptest.NewRecorder()
	NewDashboardHandler(mibLoader, outputDir).HandleGenerate(rec,
		httptest.NewRequest(http.MethodPost, "/api/dashboards/generate", http.NoBody))

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want %d: %s", rec.Code, http.StatusOK, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(outputDir, "good-mib.json")); err != nil {
		t.Errorf("the dashboard that worked was not written: %v", err)
	}
	if want := `No dashboard for module module="" error=`; !strings.Contains(logged.String(), want) {
		t.Errorf("the log does not name the failed module; want %q in:\n%s", want, logged.String())
	}
}

// TestDashboardHandler_NoStorage checks both endpoints refuse a request when
// the loader has no store.
func TestDashboardHandler_NoStorage(t *testing.T) {
	h := NewDashboardHandler(&loader.Loader{}, t.TempDir())
	tests := []struct {
		name   string
		method string
		handle http.HandlerFunc
	}{
		{"generate", http.MethodPost, h.HandleGenerate},
		{"list", http.MethodGet, h.HandleList},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tt.handle(rec, httptest.NewRequest(tt.method, "/", http.NoBody))

			if rec.Code != http.StatusInternalServerError {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
			}
			if got, want := rec.Body.String(), "MIB storage not available\n"; got != want {
				t.Errorf("body = %q, want %q", got, want)
			}
		})
	}
}
