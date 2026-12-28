package storage

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/cockroachdb/pebble"
)

// Pebble allocates the block cache outside the Go heap and frees it when the
// last reference goes, so a store that keeps one leaks its cache for good.
// These tests count references: Pebble evicts a closed store's blocks anyway,
// which leaves too little behind to see in the process's resident memory.

// requireLastReference fails unless the caller holds the only reference to
// cache. Releasing one more than exist is what Pebble panics on.
func requireLastReference(t *testing.T, cache *pebble.Cache) {
	t.Helper()

	cache.Unref()
	defer func() {
		if recover() == nil {
			t.Error("the store kept a reference to its cache")
		}
	}()
	cache.Unref()
}

func TestCloseReleasesCache(t *testing.T) {
	dir := t.TempDir()
	cache := pebble.NewCache(1 << 20)

	for range 5 {
		cache.Ref() // openWithCache takes this one over.
		store, err := openWithCache(dir, cache)
		if err != nil {
			t.Fatalf("openWithCache: %v", err)
		}
		if err := store.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	}

	requireLastReference(t, cache)
}

func TestFailedOpenReleasesCache(t *testing.T) {
	notADir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notADir, []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("seed the blocking file: %v", err)
	}
	cache := pebble.NewCache(1 << 20)

	cache.Ref() // openWithCache takes this one over.
	if _, err := openWithCache(filepath.Join(notADir, "db"), cache); err == nil {
		t.Fatal("opening a store under a regular file was allowed")
	}

	requireLastReference(t, cache)
}
