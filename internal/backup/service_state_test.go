package backup_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/backup"
	"github.com/jeremyhahn/go-netmon/internal/backup/backuptest"
)

// The runtime can start a restarting container again at any moment, and a
// paused one still has its files open, so both must be stopped like a running one.

// crashLoop is a runtime in which one service crashes again after each start.
type crashLoop struct {
	*backuptest.Engine
	service string
}

func (c *crashLoop) StartServices(ctx context.Context, services []string) error {
	if err := c.Engine.StartServices(ctx, services); err != nil {
		return err
	}
	if !slices.Contains(services, c.service) {
		return nil
	}
	return c.SetServiceState(c.service, backuptest.StateRestarting)
}

func setState(t *testing.T, e *backuptest.Engine, service, state string) {
	t.Helper()
	if err := e.SetServiceState(service, state); err != nil {
		t.Fatalf("set %s to %s: %v", service, state, err)
	}
}

// expectAllStopped returns a transfer hook that fails the test when a service
// is not stopped, and counts the transfers it saw.
func expectAllStopped(t *testing.T, e *backuptest.Engine, transfers *int) func(context.Context, string) error {
	return func(_ context.Context, volume string) error {
		*transfers++
		for _, name := range []string{"go-netmon", "webui", "prometheus", "grafana"} {
			if state := e.ServiceState(name); state != backuptest.StateExited {
				t.Errorf("%s is %s while %s is transferred, want it stopped", name, state, volume)
			}
		}
		return nil
	}
}

func TestABackupStopsAServiceThatCanRunAgain(t *testing.T) {
	for _, state := range []string{backuptest.StateRestarting, backuptest.StatePaused} {
		t.Run(state, func(t *testing.T) {
			h := newHarness(t)
			setState(t, h.engine, "webui", state)
			setState(t, h.engine, "grafana", backuptest.StateExited)
			transfers := 0
			h.engine.OnExport = expectAllStopped(t, h.engine, &transfers)

			h.backup(backup.Options{})

			if transfers == 0 {
				t.Fatal("no volume was copied")
			}
			// Exactly the stopped services come back: webui, but not grafana.
			if got, want := h.engine.Running(), []string{"go-netmon", "prometheus", "webui"}; !slices.Equal(got, want) {
				t.Errorf("running after the backup = %v, want %v", got, want)
			}
		})
	}
}

func TestARestoreStopsAServiceThatCanRunAgain(t *testing.T) {
	for _, state := range []string{backuptest.StateRestarting, backuptest.StatePaused} {
		t.Run(state, func(t *testing.T) {
			f := newRestoreFixture(t)
			// The only service that is not stopped yet, so nothing else causes the stop.
			for _, name := range []string{"go-netmon", "prometheus", "grafana"} {
				setState(t, f.engine, name, backuptest.StateExited)
			}
			setState(t, f.engine, "webui", state)
			transfers := 0
			f.engine.OnImport = expectAllStopped(t, f.engine, &transfers)

			if _, err := f.restore(backup.RestoreOptions{
				Apply: true, AllowTreeOverwrite: true, NoSafetyBackup: true,
			}); err != nil {
				t.Fatalf("Restore: %v", err)
			}
			if transfers == 0 {
				t.Fatal("no volume was replaced")
			}
		})
	}
}

// The restart after the safety backup puts the service back into its loop.
func TestARestoreStopsACrashLoopThatTheSafetyBackupStartedAgain(t *testing.T) {
	f := newRestoreFixture(t)
	setState(t, f.engine, "webui", backuptest.StateRestarting)
	transfers := 0
	f.engine.OnImport = expectAllStopped(t, f.engine, &transfers)

	svc := f.newService(backup.Config{Docker: &crashLoop{Engine: f.engine, service: "webui"}})
	if _, err := svc.Restore(context.Background(),
		backup.RestoreOptions{From: f.dir, Apply: true, AllowTreeOverwrite: true}); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if transfers == 0 {
		t.Fatal("no volume was replaced")
	}
}

func TestABackupReportsAServiceThatWasInACrashLoopBefore(t *testing.T) {
	const warning = "WARNING: these services were already restarting before the backup: webui\n"

	t.Run("still in the loop", func(t *testing.T) {
		h := newHarness(t)
		setState(t, h.engine, "webui", backuptest.StateRestarting)

		_, err := h.newService(backup.Config{Docker: &crashLoop{Engine: h.engine, service: "webui"}}).
			Backup(context.Background(), backup.Options{})
		var down *backup.NotRestartedError
		if !errors.As(err, &down) {
			t.Fatalf("Backup error = %T (%v), want *backup.NotRestartedError", err, err)
		}
		if !slices.Equal(down.Services, []string{"webui"}) {
			t.Errorf("services reported down = %v, want only webui", down.Services)
		}
		if !strings.Contains(h.output(), warning) {
			t.Errorf("the output does not name the crash loop:\n%s", h.output())
		}
	})

	// The check can meet the service between two crashes; the warning stays.
	t.Run("running at the check", func(t *testing.T) {
		h := newHarness(t)
		setState(t, h.engine, "webui", backuptest.StateRestarting)

		h.backup(backup.Options{})
		if !strings.Contains(h.output(), warning) {
			t.Errorf("the output does not name the crash loop:\n%s", h.output())
		}
	})
}
