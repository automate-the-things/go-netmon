package backup_test

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/backup"
)

// partialStop is a runtime whose stop takes down one service and then fails.
type partialStop struct {
	backup.Docker
	started []string
}

func (p *partialStop) StopServices(ctx context.Context, services []string) error {
	if err := p.Docker.StopServices(ctx, services[:1]); err != nil {
		return err
	}
	return errRuntimeGone
}

func (p *partialStop) StartServices(ctx context.Context, services []string) error {
	p.started = append(p.started, services...)
	return p.Docker.StartServices(ctx, services)
}

func TestAStopThatFailsPartwayStartsTheServicesAgain(t *testing.T) {
	h := newHarness(t)
	before := h.engine.Running()
	docker := &partialStop{Docker: h.engine}

	_, err := h.newService(backup.Config{Docker: docker}).Backup(context.Background(), backup.Options{})
	if !errors.Is(err, errRuntimeGone) {
		t.Fatalf("Backup error = %v, want the stop failure", err)
	}
	if !slices.Equal(docker.started, before) {
		t.Errorf("services started again = %v, want %v", docker.started, before)
	}
	if after := h.engine.Running(); !slices.Equal(after, before) {
		t.Errorf("running after the failed backup = %v, want %v", after, before)
	}
}

// safetyDir finds the safety backup a restore left in the default destination.
func safetyDir(t *testing.T, h *harness) string {
	t.Helper()
	entries, err := h.root.ReadDir("repo/backups")
	if err != nil {
		t.Fatalf("list backups: %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "pre-restore-") {
			return h.repo + "/backups/" + entry.Name()
		}
	}
	t.Fatal("the restore took no safety backup")
	return ""
}

func TestAFailedRestoreNamesTheSafetyBackupAndTheState(t *testing.T) {
	f := newRestoreFixture(t)
	f.engine.OnImport = func(context.Context, string) error { return errRuntimeGone }

	_, err := f.restore(backup.RestoreOptions{Apply: true, AllowTreeOverwrite: true})
	if !errors.Is(err, errRuntimeGone) {
		t.Fatalf("Restore error = %v, want the import failure", err)
	}
	for _, want := range []string{safetyDir(t, f.harness), "stack is stopped", "partly replaced"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestRestoreRefusesTheHomeDirectoryReachedThroughASymlink(t *testing.T) {
	f := newRestoreFixture(t)
	if err := f.root.MkdirAll("users/me", 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := f.root.Symlink("users/me", "home"); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	svc := f.newService(backup.Config{HomeDir: f.base + "/home"})

	for _, tree := range []string{f.base + "/home", f.base + "/users/me"} {
		_, err := svc.Restore(context.Background(), backup.RestoreOptions{From: f.dir, MIBTree: tree})
		var unsafe *backup.UnsafeTreeError
		if !errors.As(err, &unsafe) {
			t.Errorf("restore into %s: want *backup.UnsafeTreeError, got %T: %v", tree, err, err)
		}
	}
}

// A tree without regular files still holds something the operator would lose.
func TestRestoreGuardsATreeHoldingNoRegularFile(t *testing.T) {
	fixtures := map[string]func(*backup.Root) error{
		"a symlink":          func(r *backup.Root) error { return r.Symlink("elsewhere", "repo/links/current") },
		"an empty directory": func(r *backup.Root) error { return r.Mkdir("repo/links/empty", 0o755) },
	}
	for name, fill := range fixtures {
		t.Run(name, func(t *testing.T) {
			f := newRestoreFixture(t)
			if err := f.root.MkdirAll("repo/links", 0o755); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			if err := fill(f.root); err != nil {
				t.Fatalf("fill: %v", err)
			}
			opts := backup.RestoreOptions{Apply: true, MIBTree: f.repo + "/links", Only: []backup.Component{backup.ComponentMIBs}}

			_, err := f.restore(opts)
			var overwrite *backup.TreeOverwriteError
			if !errors.As(err, &overwrite) {
				t.Fatalf("want *backup.TreeOverwriteError, got %T: %v", err, err)
			}
			if overwrite.Existing != 1 {
				t.Errorf("the refusal counts %d existing entries, want 1", overwrite.Existing)
			}

			opts.AllowTreeOverwrite = true
			result, err := f.restore(opts)
			if err != nil {
				t.Fatalf("restore with the flag: %v", err)
			}
			if result.SafetyBackup == "" {
				t.Fatal("the tree was replaced without a safety backup")
			}
			archive, err := f.svc.Verify(result.SafetyBackup)
			if err != nil {
				t.Fatalf("verify the safety backup: %v", err)
			}
			defer archive.Close()
			if tree, ok := archive.Manifest.Tree(backup.ComponentMIBs); !ok || tree.Entries != 1 {
				t.Errorf("safety backup tree = %+v, %v; want one entry", tree, ok)
			}
		})
	}
}

// entryState is what a verification could change about one path.
type entryState struct {
	mode    fs.FileMode
	content string
}

func snapshot(t *testing.T, root *backup.Root, dir string, into map[string]entryState) {
	t.Helper()
	entries, err := root.ReadDir(dir)
	if err != nil {
		t.Fatalf("list %s: %v", dir, err)
	}
	for _, entry := range entries {
		name := dir + "/" + entry.Name()
		info, err := root.Lstat(name)
		if err != nil {
			t.Fatalf("lstat %s: %v", name, err)
		}
		state := entryState{mode: info.Mode()}
		if info.Mode().IsRegular() {
			data, err := root.ReadFile(name)
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			state.content = string(data)
		}
		into[name] = state
		if info.IsDir() {
			snapshot(t, root, name, into)
		}
	}
}

func TestVerifyChangesNothing(t *testing.T) {
	for _, corrupted := range []bool{false, true} {
		name := map[bool]string{false: "good archive", true: "corrupted archive"}[corrupted]
		t.Run(name, func(t *testing.T) {
			f := newRestoreFixture(t)
			archiveRoot := f.archiveRoot(f.dir)
			if corrupted {
				if err := archiveRoot.WriteFile("trees/mibs.tar.gz", []byte("damaged"), 0o600); err != nil {
					t.Fatalf("damage: %v", err)
				}
			}
			// Modes a rewrite would not reproduce by accident.
			if err := archiveRoot.Chmod(backup.ManifestFile, 0o440); err != nil {
				t.Fatalf("chmod: %v", err)
			}

			// The whole fixture: archive, repository, MIB tree and volumes.
			before, after := map[string]entryState{}, map[string]entryState{}
			snapshot(t, f.root, ".", before)
			archive, err := f.svc.Verify(f.dir)
			if err == nil {
				defer archive.Close()
			}
			if (err != nil) != corrupted {
				t.Fatalf("Verify error = %v, corrupted = %v", err, corrupted)
			}
			snapshot(t, f.root, ".", after)

			if len(before) != len(after) {
				t.Errorf("%d paths before, %d after", len(before), len(after))
			}
			for path, want := range before {
				if got := after[path]; got != want {
					t.Errorf("%s changed from mode %v (%d bytes) to mode %v (%d bytes)",
						path, want.mode, len(want.content), got.mode, len(got.content))
				}
			}
			if calls := f.engine.Calls(); len(calls) != 0 {
				t.Errorf("verification reached the runtime: %v", calls)
			}
		})
	}
}
