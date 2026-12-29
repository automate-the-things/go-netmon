package api

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/webui/storage"
)

// hookPoller calls onPush before it installs a worker.
type hookPoller struct {
	*workerPoller
	onPush func(ctx context.Context, d *storage.Device)
}

func (p *hookPoller) RegisterDevice(
	ctx context.Context, d *storage.Device, mibNames []string, filters map[string]config.ModuleFilter,
) error {
	p.onPush(ctx, d)
	return p.workerPoller.RegisterDevice(ctx, d, mibNames, filters)
}

func (p *hookPoller) UpdateDevice(
	ctx context.Context, d *storage.Device, mibNames []string, filters map[string]config.ModuleFilter,
) error {
	p.onPush(ctx, d)
	return p.workerPoller.UpdateDevice(ctx, d, mibNames, filters)
}

// heldNames returns the locked names, sorted.
func heldNames(s *Server) []string {
	s.deviceNames.mu.Lock()
	defer s.deviceNames.mu.Unlock()
	return slices.Sorted(maps.Keys(s.deviceNames.held))
}

// deviceSyncs are the two loops that push every stored device.
var deviceSyncs = []struct {
	name string
	run  func(context.Context, *Server) error
}{
	{"import", func(ctx context.Context, s *Server) error {
		s.syncImportedDevices(ctx, []string{"alpha", "bravo"}, nil)
		return nil
	}},
	{"start-up", func(ctx context.Context, s *Server) error { return s.LoadAndRegisterDevices(ctx) }},
}

// TestASyncPushesWhatIsStoredAtThePush: a device renamed or deleted after the listing is not pushed under the old name.
func TestASyncPushesWhatIsStoredAtThePush(t *testing.T) {
	t.Parallel()

	for _, sync := range deviceSyncs {
		for _, tt := range []struct {
			name, method, body string
			status             int
			want               map[string]string
		}{
			{
				"renamed", http.MethodPut, updateBody("charlie"), http.StatusOK,
				map[string]string{"alpha": "192.0.2.1", "charlie": "192.0.2.14"},
			},
			{
				"deleted", http.MethodDelete, "", http.StatusNoContent,
				map[string]string{"alpha": "192.0.2.1"},
			},
		} {
			t.Run(sync.name+" "+tt.name, func(t *testing.T) {
				t.Parallel()

				s := newTestServer(t)
				storeDevice(t, s, "alpha", "192.0.2.1")
				path := "/api/devices/" + itoa(storeDevice(t, s, "bravo", "192.0.2.14"))
				poller := newWorkerPoller()
				s.pollerClient = &hookPoller{workerPoller: poller, onPush: func(_ context.Context, d *storage.Device) {
					if d.Name != "alpha" {
						return
					}
					// The devices are listed, and bravo is not pushed yet.
					if rec := do(t, s, tt.method, path, tt.body); rec.Code != tt.status {
						t.Errorf("%s status = %d, want %d (body %q)", tt.method, rec.Code, tt.status, rec.Body.String())
					}
				}}

				if err := sync.run(t.Context(), s); err != nil {
					t.Fatalf("sync: %v", err)
				}
				if got := poller.polled(); !maps.Equal(got, tt.want) {
					t.Errorf("polled = %v, want %v", got, tt.want)
				}
			})
		}
	}
}

// TestASyncHoldsOneNamePerPush: each push runs under the lock of its own name only, and within PollerSyncBudget.
func TestASyncHoldsOneNamePerPush(t *testing.T) {
	t.Parallel()

	for _, sync := range deviceSyncs {
		t.Run(sync.name, func(t *testing.T) {
			t.Parallel()

			s := newTestServer(t)
			storeDevice(t, s, "alpha", "192.0.2.1")
			storeDevice(t, s, "bravo", "192.0.2.14")
			pushes := 0
			s.pollerClient = &hookPoller{workerPoller: newWorkerPoller(), onPush: func(ctx context.Context, d *storage.Device) {
				pushes++
				if held := heldNames(s); !slices.Equal(held, []string{d.Name}) {
					t.Errorf("names locked while %s is pushed = %v, want only its own", d.Name, held)
				}
				if deadline, ok := ctx.Deadline(); !ok || deadline.After(time.Now().Add(PollerSyncBudget)) {
					t.Errorf("push of %s has deadline %v (set: %v), want one within %v", d.Name, deadline, ok, PollerSyncBudget)
				}
			}}

			if err := sync.run(t.Context(), s); err != nil {
				t.Fatalf("sync: %v", err)
			}
			if pushes != 2 {
				t.Errorf("%d pushes, want 2", pushes)
			}
			if held := heldNames(s); len(held) != 0 {
				t.Errorf("%v still locked", held)
			}
		})
	}
}

// TestASyncGoesOnPastABusyName: a name that cannot be had is left out, and the other devices are pushed.
func TestASyncGoesOnPastABusyName(t *testing.T) {
	t.Parallel()

	for _, sync := range deviceSyncs {
		t.Run(sync.name, func(t *testing.T) {
			t.Parallel()

			s := newTestServer(t)
			storeDevice(t, s, "alpha", "192.0.2.1")
			storeDevice(t, s, "bravo", "192.0.2.14")
			poller := newWorkerPoller()
			s.pollerClient = poller
			if err := s.deviceNames.lock(t.Context(), "alpha"); err != nil {
				t.Fatalf("lock: %v", err)
			}
			// A context that has ended stands in for the wait running out.
			ended, cancel := context.WithCancel(t.Context())
			cancel()

			if err := sync.run(ended, s); err != nil {
				t.Fatalf("sync: %v", err)
			}
			if got, want := poller.polled(), map[string]string{"bravo": "192.0.2.14"}; !maps.Equal(got, want) {
				t.Errorf("polled = %v, want %v", got, want)
			}
			if held := heldNames(s); !slices.Equal(held, []string{"alpha"}) {
				t.Errorf("names locked = %v, want [alpha]", held)
			}
		})
	}
}

// TestAnImportRemovesOnlyNamesNoDeviceCarries: a removed name stored again by then, or busy, is left alone, and the busy one is logged.
func TestAnImportRemovesOnlyNamesNoDeviceCarries(t *testing.T) {
	t.Parallel()

	s := newTestServer(t)
	var logged bytes.Buffer
	s.logger = slog.New(slog.NewTextHandler(&logged, nil))
	storeDevice(t, s, "again", "192.0.2.14")
	poller := newWorkerPoller()
	for _, name := range []string{"again", "busy", "gone"} {
		poller.workers[name] = "192.0.2.14"
	}
	removals := 0
	poller.onRemove = func() {
		removals++
		if held := heldNames(s); !slices.Equal(held, []string{"busy", "gone"}) {
			t.Errorf("names locked during the removal = %v, want [busy gone]", held)
		}
	}
	s.pollerClient = poller
	if err := s.deviceNames.lock(t.Context(), "busy"); err != nil {
		t.Fatalf("lock: %v", err)
	}
	ended, cancel := context.WithCancel(t.Context())
	cancel()

	s.syncImportedDevices(ended, nil, []string{"again", "busy", "gone"})

	if removals != 1 {
		t.Errorf("%d removals, want 1", removals)
	}
	want := map[string]string{"again": "192.0.2.14", "busy": "192.0.2.14"}
	if got := poller.polled(); !maps.Equal(got, want) {
		t.Errorf("polled = %v, want %v", got, want)
	}
	if got := logged.String(); strings.Count(got, "pushing a device to the poller after an import failed") != 1 ||
		!strings.Contains(got, "device=busy") {
		t.Errorf("log = %q, want one failure, for busy", got)
	}
}

// TestAnImportUnderAnUndetachedNameReplacesTheOldWorker: the poller still polls the renamed device under the name and would refuse a registration.
func TestAnImportUnderAnUndetachedNameReplacesTheOldWorker(t *testing.T) {
	t.Parallel()

	poller := newWorkerPoller()
	s, path := renamedServer(t, poller)
	s.configBackups = t.TempDir()
	configs := newConfigService(s)
	before, err := configs.export(t.Context(), storage.ConfigExportOptions{})
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	poller.removeErr = errors.New("poller is slow")
	if rec := do(t, s, http.MethodPut, path, updateBody("gateway")); rec.Code != http.StatusOK {
		t.Fatalf("rename status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	poller.removeErr = nil

	before.Bundle.Config.Devices[0].Address = "192.0.2.15"
	if _, err := configs.apply(t.Context(), before.Bundle); err != nil {
		t.Fatalf("apply: %v", err)
	}
	if got, want := poller.polled(), map[string]string{"bastion": "192.0.2.15"}; !maps.Equal(got, want) {
		t.Errorf("polled = %v, want %v", got, want)
	}
}
