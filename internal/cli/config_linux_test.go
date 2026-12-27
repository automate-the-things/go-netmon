package cli

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// The owners of a shared directory and of a link in it. The test runs as root,
// so the link belongs to neither the caller nor the owner of the directory.
const (
	sharedDirOwner  = 1001
	sharedLinkOwner = 1002
)

// chownOrSkip gives path itself, not what it links to, to uid.
func chownOrSkip(t *testing.T, path string, uid int) {
	t.Helper()
	err := os.Lchown(path, uid, uid)
	if errors.Is(err, fs.ErrPermission) {
		t.Skipf("needs the right to change the owner of a file: %v", err)
	}
	if err != nil {
		t.Fatalf("Lchown: %v", err)
	}
}

// TestConfigExportObeysProtectedSymlinks exports through a link that the
// kernel does not follow because of fs.protected_symlinks.
func TestConfigExportObeysProtectedSymlinks(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to give a link and its directory other owners")
	}
	setting, err := os.ReadFile("/proc/sys/fs/protected_symlinks")
	if err != nil {
		t.Skipf("needs fs.protected_symlinks: %v", err)
	}
	if string(bytes.TrimSpace(setting)) != "1" {
		t.Skipf("needs fs.protected_symlinks=1, it is %s", bytes.TrimSpace(setting))
	}

	shared, targetDir := t.TempDir(), t.TempDir()
	file := filepath.Join(targetDir, "config.tar.gz")
	link := filepath.Join(shared, "link")
	if err := os.Symlink(file, link); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	chownOrSkip(t, link, sharedLinkOwner)
	chownOrSkip(t, shared, sharedDirOwner)
	if err := os.Chmod(shared, 0o777|os.ModeSticky); err != nil {
		t.Fatalf("Chmod: %v", err)
	}

	for name, path := range pathsToLink(t, link) {
		t.Run(name, func(t *testing.T) {
			writeOldExport(t, file, 0o644)
			if err := exportTo(t, path); !errors.Is(err, fs.ErrPermission) {
				t.Errorf("error = %v, want a permission error", err)
			}
			assertFile(t, file, []byte("old"), 0o644)
			assertOnlyFile(t, targetDir, "config.tar.gz")

			if err := os.Remove(file); err != nil {
				t.Fatalf("Remove: %v", err)
			}
			if err := exportTo(t, path); !errors.Is(err, fs.ErrPermission) {
				t.Errorf("no file behind the link: error = %v, want a permission error", err)
			}
			if entries, err := os.ReadDir(targetDir); err != nil || len(entries) != 0 {
				t.Errorf("directory holds %v (%v), want nothing", entries, err)
			}
		})
	}
}
