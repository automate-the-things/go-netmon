package storage

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/cockroachdb/pebble"
)

// cacheReleased reports whether no reference on cache is left. Pebble exports
// no reference count, but Unref panics when there is nothing to release. When a
// reference is left, the call releases it.
func cacheReleased(cache *pebble.Cache) (released bool) {
	defer func() { released = recover() != nil }()
	cache.Unref()
	return false
}

func TestCloseReleasesTheBlockCache(t *testing.T) {
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	// A reference of the test's own shows that Close releases one, not more.
	cache := store.cache
	cache.Ref()

	for range 2 {
		if err := store.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	}

	if cacheReleased(cache) {
		t.Fatal("closing twice released a reference the store does not own")
	}
	if !cacheReleased(cache) {
		t.Fatal("the closed store still holds a reference on its block cache")
	}
}

func TestFailedOpenReleasesTheBlockCache(t *testing.T) {
	// A regular file where the store directory should be makes the open fail.
	path := filepath.Join(t.TempDir(), "store")
	if err := os.WriteFile(path, []byte("not a store"), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}

	cache := pebble.NewCache(1 << 20)
	if store, err := open(path, cache); err == nil {
		_ = store.Close()
		t.Fatal("open accepted a regular file as a store directory")
	}

	if !cacheReleased(cache) {
		t.Fatal("the failed open kept its reference on the block cache")
	}
}
