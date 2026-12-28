package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/webui/storage"
)

// startMIBDelete deletes MIB 2 in the background.
func startMIBDelete(ctx context.Context, s *Server) <-chan *httptest.ResponseRecorder {
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		s.router.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodDelete, "/api/mibs/2", http.NoBody))
		done <- rec
	}()
	return done
}

// TestMIBDeleteWaitsForTheImport checks a delete removes nothing while an import
// runs, and completes after it.
func TestMIBDeleteWaitsForTheImport(t *testing.T) {
	s := damagedStoreServer(t)
	if err := s.mibImports.lock(t.Context()); err != nil {
		t.Fatalf("take the import lock: %v", err)
	}

	ctx := &waitSignalContext{Context: t.Context(), waiting: make(chan struct{})}
	done := startMIBDelete(ctx, s)
	select {
	case rec := <-done:
		t.Fatalf("the delete did not wait for the import: %d %q", rec.Code, rec.Body)
	case <-ctx.waiting:
	}
	if _, err := s.storage.GetMIB(t.Context(), 2); err != nil {
		t.Errorf("read the MIB while the import runs: %v", err)
	}

	s.mibImports.unlock()
	if rec := <-done; rec.Code != http.StatusNoContent {
		t.Errorf("delete = %d %q, want 204", rec.Code, rec.Body)
	}
	if _, err := s.storage.GetMIB(t.Context(), 2); !errors.Is(err, storage.ErrMIBNotFound) {
		t.Errorf("read the deleted MIB: %v, want ErrMIBNotFound", err)
	}

	// The delete gave the lock back.
	next, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.mibImports.lock(next); err != nil {
		t.Errorf("the delete still holds the import lock: %v", err)
	}
}

// TestCanceledMIBDeleteStopsWaiting checks a canceled delete ends its wait and
// deletes nothing.
func TestCanceledMIBDeleteStopsWaiting(t *testing.T) {
	s := damagedStoreServer(t)
	if err := s.mibImports.lock(t.Context()); err != nil {
		t.Fatalf("take the import lock: %v", err)
	}
	defer s.mibImports.unlock()

	parent, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx := &waitSignalContext{Context: parent, waiting: make(chan struct{})}
	done := startMIBDelete(ctx, s)
	select {
	case rec := <-done:
		t.Fatalf("the delete did not wait for the import: %d %q", rec.Code, rec.Body)
	case <-ctx.waiting:
	}

	cancel()
	// The status a canceled import answers.
	if rec := <-done; rec.Code != http.StatusInternalServerError {
		t.Errorf("canceled delete = %d %q, want 500", rec.Code, rec.Body)
	}
	if _, err := s.storage.GetMIB(t.Context(), 2); err != nil {
		t.Errorf("read the MIB after the canceled delete: %v", err)
	}
}
