package backup_test

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/backup"
)

// A backup that cannot finish must not leave one that looks finished.

// failingDocker is a runtime that fails one named operation.
//
// It wraps a working one rather than reimplementing it, so a test names the
// single thing that goes wrong and everything else behaves.
type failingDocker struct {
	backup.Docker

	failOn string
	err    error
}

func (f *failingDocker) fails(op string) bool { return f.failOn == op }

func (f *failingDocker) ExportVolume(ctx context.Context, volume string, w io.Writer) error {
	if f.fails("ExportVolume") {
		return f.err
	}
	return f.Docker.ExportVolume(ctx, volume, w)
}

func (f *failingDocker) VolumeBytes(ctx context.Context, volume string) (int64, error) {
	if f.fails("VolumeBytes") {
		return 0, f.err
	}
	return f.Docker.VolumeBytes(ctx, volume)
}

func (f *failingDocker) ImageID(ctx context.Context, image string) (string, error) {
	if f.fails("ImageID") {
		return "", f.err
	}
	return f.Docker.ImageID(ctx, image)
}

func (f *failingDocker) StartServices(ctx context.Context, services []string) error {
	if f.fails("StartServices") {
		return f.err
	}
	return f.Docker.StartServices(ctx, services)
}

var errRuntimeGone = errors.New("cannot connect to the docker daemon")

// backupWith runs a backup against a runtime that fails one operation, and
// returns the error rather than failing the test.
func backupWith(t *testing.T, h *harness, failOn string, opts backup.Options) error {
	t.Helper()

	svc := h.newService(backup.Config{
		Docker: &failingDocker{Docker: h.engine, failOn: failOn, err: errRuntimeGone},
	})
	_, err := svc.Backup(context.Background(), opts)
	return err
}

// TestAFailedExportFailsTheBackup is the central one. A volume that cannot be
// read is the difference between a backup and an empty file with a confident
// name.
func TestAFailedExportFailsTheBackup(t *testing.T) {
	h := newHarness(t)

	err := backupWith(t, h, "ExportVolume", backup.Options{})
	if err == nil {
		t.Fatal("a backup whose volume export failed reported success")
	}
	if !errors.Is(err, errRuntimeGone) {
		t.Errorf("error was %v, want the runtime failure that caused it", err)
	}
}

// TestAFailureRecordingTheManifestStopsTheBackup covers the last step. The
// manifest is what a restore reads to know what it is restoring, so a backup
// whose manifest could not be completed must not be left looking finished.
func TestAFailureRecordingTheManifestStopsTheBackup(t *testing.T) {
	h := newHarness(t)

	// Resolving each service's image id happens while the manifest is filled.
	err := backupWith(t, h, "ImageID", backup.Options{})
	if err == nil {
		t.Fatal("a backup whose manifest could not be completed reported success")
	}
	if !errors.Is(err, errRuntimeGone) {
		t.Errorf("error was %v, want the runtime failure", err)
	}
}

// TestTheStackIsRestartedEvenWhenTheBackupFails is the property an operator
// depends on most: a failed backup must not leave the monitoring stack down.
func TestTheStackIsRestartedEvenWhenTheBackupFails(t *testing.T) {
	h := newHarness(t)

	before := h.engine.Running()
	if len(before) == 0 {
		t.Fatal("the fixture has nothing running, so there is nothing to restore")
	}

	if err := backupWith(t, h, "ExportVolume", backup.Options{}); err == nil {
		t.Fatal("the backup did not fail")
	}

	after := h.engine.Running()
	if len(after) != len(before) {
		t.Errorf("after a failed backup %d services are running, want the %d that were: "+
			"a backup that fails must not leave the stack stopped", len(after), len(before))
	}
}

// partialStart is a runtime whose start brings up one service and then fails.
type partialStart struct {
	backup.Docker
}

func (p *partialStart) StartServices(ctx context.Context, services []string) error {
	if err := p.Docker.StartServices(ctx, services[:1]); err != nil {
		return err
	}
	return errRuntimeGone
}

func TestACompleteBackupWhoseServicesStayDownIsAnError(t *testing.T) {
	h := newHarness(t)
	before := h.engine.Running()

	_, err := h.newService(backup.Config{Docker: &partialStart{Docker: h.engine}}).
		Backup(context.Background(), backup.Options{Name: "stays-down"})
	var down *backup.NotRestartedError
	if !errors.As(err, &down) {
		t.Fatalf("Backup error = %T (%v), want *backup.NotRestartedError", err, err)
	}
	if !errors.Is(err, errRuntimeGone) {
		t.Errorf("Backup error = %v, want it to wrap the start failure", err)
	}
	if !slices.Equal(down.Services, before[1:]) {
		t.Errorf("services reported down = %v, want %v", down.Services, before[1:])
	}
	for _, want := range append([]string{"backup is complete", down.Dir}, before[1:]...) {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}

	archive, err := h.svc.Verify(down.Dir)
	if err != nil {
		t.Fatalf("the backup reported as complete does not verify: %v", err)
	}
	if err := archive.Close(); err != nil {
		t.Errorf("close the archive: %v", err)
	}
}

// exitingStart is a runtime whose start succeeds although one service exits
// after a while.
type exitingStart struct {
	backup.Docker

	service string
	after   time.Duration
}

func (e *exitingStart) StartServices(ctx context.Context, services []string) error {
	if err := e.Docker.StartServices(ctx, services); err != nil {
		return err
	}
	if e.after == 0 {
		return e.StopServices(ctx, []string{e.service})
	}
	time.AfterFunc(e.after, func() {
		// The engine refuses only an unknown service, which the test would see.
		_ = e.StopServices(context.WithoutCancel(ctx), []string{e.service})
	})
	return nil
}

// blindStart is a runtime that does not answer the first query after a start.
type blindStart struct {
	backup.Docker

	blind bool
}

var errQueryFailed = errors.New("the state query timed out")

func (b *blindStart) StartServices(ctx context.Context, services []string) error {
	b.blind = true
	return b.Docker.StartServices(ctx, services)
}

func (b *blindStart) RunningServices(ctx context.Context) ([]string, error) {
	if b.blind {
		b.blind = false
		return nil, errQueryFailed
	}
	return b.Docker.RunningServices(ctx)
}

func TestAServiceThatIsDownAfterASuccessfulStartIsAnError(t *testing.T) {
	h := newHarness(t)

	_, err := h.newService(backup.Config{Docker: &exitingStart{Docker: h.engine, service: "webui"}}).
		Backup(context.Background(), backup.Options{Name: "exits"})
	var down *backup.NotRestartedError
	if !errors.As(err, &down) {
		t.Fatalf("Backup error = %T (%v), want *backup.NotRestartedError", err, err)
	}
	if !slices.Equal(down.Services, []string{"webui"}) {
		t.Errorf("services reported down = %v, want only webui", down.Services)
	}
	for _, want := range []string{"backup is complete", down.Dir, "are down: webui"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	if !strings.Contains(h.output(), "WARNING: these services are down after the restart: webui\n") {
		t.Errorf("the output does not warn about the service that is down:\n%s", h.output())
	}
}

// The default wait sees an exit shortly after the start, costs a backup only a
// few seconds and is not downtime: the services run during it.
func TestTheDefaultWaitSeesAServiceThatExitsShortlyAfterItsStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(t)
		svc := func(docker backup.Docker) *backup.Service {
			return h.newService(backup.Config{
				Docker: docker, Now: time.Now, RestartWait: backup.DefaultRestartWait,
			})
		}

		began := time.Now()
		result, err := svc(h.engine).Backup(context.Background(), backup.Options{Name: "stays-up"})
		if err != nil {
			t.Fatalf("Backup: %v", err)
		}
		if waited := time.Since(began); waited != backup.DefaultRestartWait || waited > 5*time.Second {
			t.Errorf("the backup waited %v, want %v and at most 5s", waited, backup.DefaultRestartWait)
		}
		if result.Downtime != 0 {
			t.Errorf("downtime = %v, want the wait after the start left out", result.Downtime)
		}

		_, err = svc(&exitingStart{Docker: h.engine, service: "webui", after: 2 * time.Second}).
			Backup(context.Background(), backup.Options{Name: "exits"})
		var down *backup.NotRestartedError
		if !errors.As(err, &down) || !slices.Equal(down.Services, []string{"webui"}) {
			t.Errorf("Backup error = %T (%v), want webui reported down", err, err)
		}
	})
}

func TestServicesWhoseStateIsUnknownAreNotReportedDown(t *testing.T) {
	for name, startErr := range map[string]error{"start failed": errRuntimeGone, "start succeeded": nil} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			before := h.engine.Running()
			var runtime backup.Docker = h.engine
			restarted := before
			if startErr != nil {
				runtime = &partialStart{Docker: h.engine}
				restarted = before[:1]
			}

			_, err := h.newService(backup.Config{Docker: &blindStart{Docker: runtime}}).
				Backup(context.Background(), backup.Options{Name: "unknown"})
			if got := h.engine.Running(); !slices.Equal(got, restarted) {
				t.Fatalf("services running after the backup = %v, want %v", got, restarted)
			}
			var unverified *backup.RestartUnverifiedError
			if !errors.As(err, &unverified) {
				t.Fatalf("Backup error = %T (%v), want *backup.RestartUnverifiedError", err, err)
			}
			var down *backup.NotRestartedError
			if errors.As(err, &down) {
				t.Errorf("Backup error = %v, want no service reported down", err)
			}
			if !errors.Is(err, errQueryFailed) {
				t.Errorf("Backup error = %v, want it to wrap the query failure", err)
			}
			if startErr != nil && (!errors.Is(err, startErr) || !strings.Contains(err.Error(), startErr.Error())) {
				t.Errorf("Backup error = %v, want it to wrap and mention the start failure", err)
			}
			if !slices.Equal(unverified.Services, before) {
				t.Errorf("services not verified = %v, want %v", unverified.Services, before)
			}
			for _, want := range append([]string{"backup is complete", "not verified", unverified.Dir}, before...) {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not mention %q", err, want)
				}
			}
			if !strings.Contains(h.output(), "WARNING: could not verify that these services run again: "+
				strings.Join(before, ", ")) {
				t.Errorf("the output does not warn about the unknown state:\n%s", h.output())
			}

			archive, err := h.svc.Verify(unverified.Dir)
			if err != nil {
				t.Fatalf("the backup reported as complete does not verify: %v", err)
			}
			if err := archive.Close(); err != nil {
				t.Errorf("close the archive: %v", err)
			}
		})
	}
}

// The safety backup is complete and the restore starts the whole stack at its
// end, so a restart that fails in between does not stop the restore.
func TestARestoreContinuesWhenOnlyTheSafetyBackupsRestartFailed(t *testing.T) {
	for name, runtime := range map[string]func(backup.Docker) backup.Docker{
		"the start fails": func(d backup.Docker) backup.Docker { return &partialStart{Docker: d} },
		"a service exits": func(d backup.Docker) backup.Docker { return &exitingStart{Docker: d, service: "webui"} },
		"state unknown":   func(d backup.Docker) backup.Docker { return &blindStart{Docker: &partialStart{Docker: d}} },
	} {
		t.Run(name, func(t *testing.T) {
			f := newRestoreFixture(t)
			svc := f.newService(backup.Config{Docker: runtime(f.engine)})

			result, err := svc.Restore(context.Background(),
				backup.RestoreOptions{From: f.dir, Apply: true, AllowTreeOverwrite: true})
			if err != nil {
				t.Fatalf("Restore: %v", err)
			}
			if want := safetyDir(t, f.harness); result.SafetyBackup != want {
				t.Errorf("safety backup = %q, want %q", result.SafetyBackup, want)
			}
		})
	}
}

// TestAConfigFileThatIsGoneIsWarnedAboutAndNotClaimed checks a missing config file is warned about and left out of the manifest.
func TestAConfigFileThatIsGoneIsWarnedAboutAndNotClaimed(t *testing.T) {
	h := newHarness(t)

	if err := h.root.Remove("repo/prometheus.yml"); err != nil {
		t.Fatalf("remove the fixture config: %v", err)
	}

	result, err := h.svc.Backup(context.Background(),
		backup.Options{Only: []backup.Component{backup.ComponentConfig}})
	if err != nil {
		t.Fatalf("an absent config file aborted the backup: %v", err)
	}

	if !strings.Contains(h.output(), "prometheus.yml") {
		t.Errorf("nothing in the output mentions the missing file:\n%s", h.output())
	}
	if !strings.Contains(h.output(), "WARNING") {
		t.Errorf("the omission was not reported as a warning:\n%s", h.output())
	}
	for _, recorded := range result.Manifest.ConfigFiles {
		if strings.Contains(recorded.Path, "prometheus.yml") {
			t.Errorf("the manifest lists %q, which was never archived; "+
				"a restore would claim to put it back", recorded.Path)
		}
	}
	// The files that are there are still recorded, so the omission is narrow.
	if len(result.Manifest.ConfigFiles) == 0 {
		t.Error("no config files were recorded at all")
	}
}

// TestABackupIntoAnUnusableDirectoryFails blocks the destination with a regular file (ENOTDIR holds for root too) and expects failure.
func TestABackupIntoAnUnusableDirectoryFails(t *testing.T) {
	h := newHarness(t)

	if err := h.root.WriteFile("blocked", []byte("a file, not a directory\n"), 0o644); err != nil {
		t.Fatalf("prepare: %v", err)
	}

	_, err := h.svc.Backup(context.Background(), backup.Options{
		// Below a regular file: creating anything here is ENOTDIR whoever asks.
		OutputDir: filepath.Join(h.base, "blocked", "backups"),
		Name:      "attempt",
	})
	if err == nil {
		t.Fatal("a backup into a directory that cannot exist reported success")
	}

	// And the stack is back up regardless.
	if len(h.engine.Running()) == 0 {
		t.Error("a backup that could not write left the stack stopped")
	}
}

// TestABackupRefusesToOverwriteAnExistingArchive is the other half of the same
// concern: an archive that is already there is not silently replaced, because
// the one being overwritten may be the only good one.
func TestABackupRefusesToOverwriteAnExistingArchive(t *testing.T) {
	h := newHarness(t)

	first := h.backup(backup.Options{Name: "same-name"})
	if first == nil {
		t.Fatal("the first backup did not run")
	}

	_, err := h.svc.Backup(context.Background(), backup.Options{Name: "same-name"})
	if err == nil {
		t.Fatal("a second backup silently reused the first one's directory")
	}
	var exists *backup.ExistsError
	if !errors.As(err, &exists) {
		t.Errorf("error was %T (%v), want *backup.ExistsError", err, err)
	}
}
