package backup

import (
	"bytes"
	"io/fs"
	"os"
	"testing"
)

// readOnlyTree seeds a tree whose directories do not allow writing and returns
// it as a tar stream.
func readOnlyTree(t *testing.T) []byte {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory modes, so this only means something as an ordinary user")
	}
	src := newTestRoot(t, "source")
	seed(t, src, map[string]string{"tree/ro/a.txt": "a", "tree/ro/sub/b.txt": "b", "tree/rw/c.txt": "c"})
	chmodAll(t, src, 0o555, "tree/ro/sub", "tree/ro")
	t.Cleanup(func() { chmodAll(t, src, 0o755, "tree/ro", "tree/ro/sub") })

	var buf bytes.Buffer
	if _, err := WriteTree(src, "tree", &buf); err != nil {
		t.Fatalf("WriteTree: %v", err)
	}
	return buf.Bytes()
}

func chmodAll(t *testing.T, root *Root, mode fs.FileMode, names ...string) {
	t.Helper()
	for _, name := range names {
		if err := root.Chmod(name, mode); err != nil {
			t.Errorf("chmod %s: %v", name, err)
		}
	}
}

func assertReadOnlyTree(t *testing.T, dst *Root) {
	t.Helper()
	for name, want := range map[string]string{"ro/a.txt": "a", "ro/sub/b.txt": "b", "rw/c.txt": "c"} {
		if got, err := dst.ReadFile("out/" + name); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q", name, got, err, want)
		}
	}
	for name, want := range map[string]fs.FileMode{"ro": 0o555, "ro/sub": 0o555, "rw": 0o755} {
		info, err := dst.Stat("out/" + name)
		if err != nil {
			t.Errorf("stat %s: %v", name, err)
			continue
		}
		if info.Mode().Perm() != want {
			t.Errorf("%s has mode %o, want %o", name, info.Mode().Perm(), want)
		}
	}
}

// A directory's mode must not stop the restore from writing what is inside it.
func TestExtractTreeFillsAReadOnlyDirectory(t *testing.T) {
	stream := readOnlyTree(t)
	dst := newTestRoot(t, "destination")
	if _, err := ExtractTree(dst, "out", bytes.NewReader(stream)); err != nil {
		t.Fatalf("ExtractTree: %v", err)
	}
	t.Cleanup(func() { chmodAll(t, dst, 0o755, "out/ro", "out/ro/sub") })
	assertReadOnlyTree(t, dst)
}

// The usual destination is the tree the backup came from, which holds the same
// read-only directories: they must not stop it from being emptied halfway.
func TestExtractTreeReplacesAReadOnlyDirectory(t *testing.T) {
	stream := readOnlyTree(t)
	dst := newTestRoot(t, "destination")
	seed(t, dst, map[string]string{"out/ro/stale.txt": "stale", "out/ro/sub/stale.txt": "stale"})
	chmodAll(t, dst, 0o555, "out/ro/sub", "out/ro")
	t.Cleanup(func() { chmodAll(t, dst, 0o755, "out/ro", "out/ro/sub") })

	if _, err := ExtractTree(dst, "out", bytes.NewReader(stream)); err != nil {
		t.Fatalf("ExtractTree: %v", err)
	}
	assertReadOnlyTree(t, dst)
	if _, err := dst.Lstat("out/ro/stale.txt"); !isNotExist(err) {
		t.Errorf("a stale file survived the replacement: %v", err)
	}
}
