package api

import (
	"bytes"
	"context"
	"errors"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/webui/storage"
)

// updateBody is a device update that keeps the address storeDevice was given.
func updateBody(name string) string {
	return `{"name":"` + name + `","address":"192.0.2.14","snmp_version":"` + pollableVersionV + `","community":"public"}`
}

// TestRenamingADeviceRemovesTheOldNameFromThePoller: the old name goes once, after the record is saved and before the new name is pushed.
func TestRenamingADeviceRemovesTheOldNameFromThePoller(t *testing.T) {
	s := newTestServer(t)
	poller := &recordingPoller{}
	var stored, pushed []string
	poller.onRemove = func() {
		stored = storedDeviceNames(t, s)
		pushed = poller.calls(&poller.updated)
	}
	s.pollerClient = poller
	id := storeDevice(t, s, "bastion", "192.0.2.14")

	rec := do(t, s, http.MethodPut, "/api/devices/"+itoa(id), updateBody("gateway"))
	if rec.Code != http.StatusOK {
		t.Fatalf("rename status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}

	if got := poller.calls(&poller.removed); !slices.Equal(got, []string{"bastion"}) {
		t.Errorf("poller removals = %v, want [bastion]", got)
	}
	if got := poller.calls(&poller.updated); !slices.Equal(got, []string{"gateway"}) {
		t.Errorf("poller updates = %v, want [gateway]", got)
	}
	if !slices.Equal(stored, []string{"gateway"}) {
		t.Errorf("storage held %v when the old name was removed, want [gateway]", stored)
	}
	if len(pushed) != 0 {
		t.Errorf("%v was pushed before the old name was removed", pushed)
	}
}

func TestUpdatingADeviceWithoutARenameRemovesNothing(t *testing.T) {
	s := newTestServer(t)
	poller := &recordingPoller{}
	s.pollerClient = poller
	id := storeDevice(t, s, "bastion", "192.0.2.14")

	rec := do(t, s, http.MethodPut, "/api/devices/"+itoa(id), updateBody("bastion"))
	if rec.Code != http.StatusOK {
		t.Fatalf("update status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if got := poller.calls(&poller.removed); len(got) != 0 {
		t.Errorf("poller removals = %v, want none", got)
	}
	if got := poller.calls(&poller.updated); !slices.Equal(got, []string{"bastion"}) {
		t.Errorf("poller updates = %v, want [bastion]", got)
	}
}

// TestARenameSurvivesAPollerFailure: the rename is saved and the new name still pushed when the poller refuses the removal.
func TestARenameSurvivesAPollerFailure(t *testing.T) {
	s := newTestServer(t)
	poller := &recordingPoller{err: errors.New("poller is down")}
	s.pollerClient = poller
	id := storeDevice(t, s, "bastion", "192.0.2.14")

	rec := do(t, s, http.MethodPut, "/api/devices/"+itoa(id), updateBody("gateway"))
	if rec.Code != http.StatusOK {
		t.Fatalf("rename status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if names := storedDeviceNames(t, s); !slices.Equal(names, []string{"gateway"}) {
		t.Errorf("devices = %v, want [gateway]", names)
	}
	if got := poller.calls(&poller.updated); !slices.Equal(got, []string{"gateway"}) {
		t.Errorf("poller updates = %v, want [gateway]", got)
	}
}

// TestAFailedDetachOfARenameIsLoggedAsARename: the warning says the device was renamed, not that it was not deleted.
func TestAFailedDetachOfARenameIsLoggedAsARename(t *testing.T) {
	s := newTestServer(t)
	s.pollerClient = &recordingPoller{err: errors.New("poller is down")}
	id := storeDevice(t, s, "bastion", "192.0.2.14")

	var logged bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logged)
	defer log.SetOutput(previous)
	rec := do(t, s, http.MethodPut, "/api/devices/"+itoa(id), updateBody("gateway"))
	log.SetOutput(previous)

	if rec.Code != http.StatusOK {
		t.Fatalf("rename status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	want := `poller: device "bastion" was renamed but may still be polled under this name` +
		` because the poller could not be told to stop polling it: poller is down`
	if got := logged.String(); !strings.Contains(got, want) {
		t.Errorf("log = %q, want it to contain %q", got, want)
	}
}

// deadlinePoller records the deadline an update was pushed under.
type deadlinePoller struct {
	*recordingPoller
	deadline time.Time
}

func (p *deadlinePoller) UpdateDevice(
	ctx context.Context, d *storage.Device, mibNames []string, filters map[string]config.ModuleFilter,
) error {
	p.deadline, _ = ctx.Deadline()
	return p.recordingPoller.UpdateDevice(ctx, d, mibNames, filters)
}

// TestARenameStaysWithinTheHandlerBudget: the removal and the push share one budget, so a silent poller cannot outlast the write deadline.
func TestARenameStaysWithinTheHandlerBudget(t *testing.T) {
	s := newTestServer(t)
	poller := &deadlinePoller{recordingPoller: &recordingPoller{}}
	s.pollerClient = poller
	id := storeDevice(t, s, "bastion", "192.0.2.14")

	rec := do(t, s, http.MethodPut, "/api/devices/"+itoa(id), updateBody("gateway"))
	latest := time.Now().Add(HandlerBudget)
	if rec.Code != http.StatusOK {
		t.Fatalf("rename status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if poller.deadline.IsZero() || poller.deadline.After(latest) {
		t.Errorf("push deadline = %v, want one no later than %v", poller.deadline, latest)
	}
}

// workerPoller keeps one worker per name, as the poller does: a registration of a name it holds changes nothing.
type workerPoller struct {
	*recordingPoller
	mu        sync.Mutex
	workers   map[string]string // the address polled under each name
	removeErr error
}

func newWorkerPoller() *workerPoller {
	return &workerPoller{recordingPoller: &recordingPoller{}, workers: map[string]string{}}
}

func (p *workerPoller) RegisterDevice(
	_ context.Context, d *storage.Device, _ []string, _ map[string]config.ModuleFilter,
) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, held := p.workers[d.Name]; !held {
		p.workers[d.Name] = d.Address
	}
	return nil
}

func (p *workerPoller) UpdateDevice(
	_ context.Context, d *storage.Device, _ []string, _ map[string]config.ModuleFilter,
) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.workers[d.Name] = d.Address
	return nil
}

func (p *workerPoller) RemoveDevice(_ context.Context, name string) error {
	if p.onRemove != nil {
		p.onRemove()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.removeErr != nil {
		return p.removeErr
	}
	delete(p.workers, name)
	return nil
}

// polled returns the address polled under each name.
func (p *workerPoller) polled() map[string]string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.workers)
}

// deviceBodyAt is a device write with an address of its own.
func deviceBodyAt(name, address string) string {
	return strings.Replace(updateBody(name), "192.0.2.14", address, 1)
}

// serveDevice runs one device request; unlike do it is safe outside the test's goroutine.
func serveDevice(ctx context.Context, s *Server, method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.router.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx))
	return rec
}

// renamedServer has a device "bastion" at 192.0.2.14 that poller polls.
func renamedServer(t *testing.T, poller *workerPoller) (*Server, string) {
	t.Helper()
	s := newTestServer(t)
	s.pollerClient = poller
	id := storeDevice(t, s, "bastion", "192.0.2.14")
	poller.workers["bastion"] = "192.0.2.14"
	return s, "/api/devices/" + itoa(id)
}

// TestADeviceCreatedUnderAFreedNameIsPolled: a device that takes the old name while a rename is under way keeps its worker.
func TestADeviceCreatedUnderAFreedNameIsPolled(t *testing.T) {
	t.Parallel()

	poller := newWorkerPoller()
	s, path := renamedServer(t, poller)
	created := make(chan int, 1)
	var once sync.Once
	poller.onRemove = func() {
		once.Do(func() {
			answered := make(chan struct{})
			go func() {
				defer close(answered)
				created <- serveDevice(t.Context(), s, http.MethodPost, "/api/devices", deviceBodyAt("bastion", "192.0.2.15")).Code
			}()
			// The create either finishes here or waits for the rename.
			select {
			case <-answered:
			case <-time.After(50 * time.Millisecond):
			}
		})
	}

	if rec := do(t, s, http.MethodPut, path, updateBody("gateway")); rec.Code != http.StatusOK {
		t.Fatalf("rename status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if code := <-created; code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201", code)
	}
	want := map[string]string{"gateway": "192.0.2.14", "bastion": "192.0.2.15"}
	if got := poller.polled(); !maps.Equal(got, want) {
		t.Errorf("polled = %v, want %v", got, want)
	}
}

// TestADeviceCreatedUnderAnUndetachedNameReplacesTheOldWorker: the poller still polls the renamed device under the name and would refuse a registration.
func TestADeviceCreatedUnderAnUndetachedNameReplacesTheOldWorker(t *testing.T) {
	t.Parallel()

	poller := newWorkerPoller()
	poller.removeErr = errors.New("poller is slow")
	s, path := renamedServer(t, poller)

	if rec := do(t, s, http.MethodPut, path, updateBody("gateway")); rec.Code != http.StatusOK {
		t.Fatalf("rename status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if rec := do(t, s, http.MethodPost, "/api/devices", deviceBodyAt("bastion", "192.0.2.15")); rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201 (body %q)", rec.Code, rec.Body.String())
	}
	want := map[string]string{"gateway": "192.0.2.14", "bastion": "192.0.2.15"}
	if got := poller.polled(); !maps.Equal(got, want) {
		t.Errorf("polled = %v, want %v", got, want)
	}
}

// cancelPoller loses its client during a removal and then honors the context it was given.
type cancelPoller struct {
	*workerPoller
	cancel context.CancelFunc
}

func (p *cancelPoller) RemoveDevice(ctx context.Context, name string) error {
	p.cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	return p.workerPoller.RemoveDevice(ctx, name)
}

// TestARenameOutlivesItsClient: a client that goes away after the save neither stops the poller sync nor leaves a name locked.
func TestARenameOutlivesItsClient(t *testing.T) {
	t.Parallel()

	poller := newWorkerPoller()
	s, path := renamedServer(t, poller)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.pollerClient = &cancelPoller{workerPoller: poller, cancel: cancel}

	if rec := serveDevice(ctx, s, http.MethodPut, path, updateBody("gateway")); rec.Code != http.StatusOK {
		t.Fatalf("rename status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if got, want := poller.polled(), map[string]string{"gateway": "192.0.2.14"}; !maps.Equal(got, want) {
		t.Errorf("polled = %v, want %v", got, want)
	}
	if len(s.deviceNames.held) != 0 {
		t.Errorf("%d names are still locked", len(s.deviceNames.held))
	}
}

// TestADeviceWriteGivesUpWaitingForABusyName: a request that stops waiting changes nothing and leaves no name locked.
func TestADeviceWriteGivesUpWaitingForABusyName(t *testing.T) {
	t.Parallel()

	poller := newWorkerPoller()
	s, path := renamedServer(t, poller)
	if err := s.deviceNames.lock(t.Context(), "bastion"); err != nil {
		t.Fatalf("lock: %v", err)
	}
	gone, cancel := context.WithCancel(t.Context())
	cancel()

	for _, tt := range []struct{ method, path, body string }{
		{http.MethodPost, "/api/devices", updateBody("bastion")},
		{http.MethodPut, path, updateBody("a-gateway")},
		{http.MethodPut, path, updateBody("gateway")},
		{http.MethodDelete, path, ""},
	} {
		if rec := serveDevice(gone, s, tt.method, tt.path, tt.body); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s %s = %d, want 503 (body %q)", tt.method, tt.body, rec.Code, rec.Body.String())
		}
	}
	s.syncDeviceWithPoller(gone, 1, "test")

	s.deviceNames.unlock("bastion")
	if len(s.deviceNames.held) != 0 {
		t.Errorf("%d names are still locked", len(s.deviceNames.held))
	}
	if names := storedDeviceNames(t, s); !slices.Equal(names, []string{"bastion"}) {
		t.Errorf("devices = %v, want [bastion]", names)
	}
}

// slowPoller answers a removal and an update late and, as the poller does, installs no worker for a caller that gave up.
type slowPoller struct {
	*workerPoller
	removal, update time.Duration
}

func (p *slowPoller) RemoveDevice(ctx context.Context, name string) error {
	// The poller stops the worker whether or not its caller waits for the answer.
	if err := p.workerPoller.RemoveDevice(ctx, name); err != nil {
		return err
	}
	return waitFor(ctx, p.removal)
}

func (p *slowPoller) UpdateDevice(
	ctx context.Context, d *storage.Device, mibNames []string, filters map[string]config.ModuleFilter,
) error {
	if err := waitFor(ctx, p.update); err != nil {
		return err
	}
	return p.workerPoller.UpdateDevice(ctx, d, mibNames, filters)
}

// waitFor waits for d, or fails when ctx ends first.
func waitFor(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// TestAContendedRenameStillPushesTheNewName: a long wait for the name and a slow removal leave the push enough time.
func TestAContendedRenameStillPushesTheNewName(t *testing.T) {
	t.Parallel()

	const almostAll = PollerSyncBudget - 500*time.Millisecond
	poller := newWorkerPoller()
	s, path := renamedServer(t, poller)
	s.pollerClient = &slowPoller{workerPoller: poller, removal: almostAll, update: PollerRequestTimeout / 2}
	if err := s.deviceNames.lock(t.Context(), "bastion"); err != nil {
		t.Fatalf("lock: %v", err)
	}
	time.AfterFunc(almostAll, func() { s.deviceNames.unlock("bastion") })

	start := time.Now()
	rec := serveDevice(t.Context(), s, http.MethodPut, path, updateBody("gateway"))
	if rec.Code != http.StatusOK {
		t.Fatalf("rename status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if elapsed := time.Since(start); elapsed < almostAll || elapsed >= ServerWriteTimeout {
		t.Errorf("the rename took %v, want at least %v and less than %v", elapsed, almostAll, ServerWriteTimeout)
	}
	if got, want := poller.polled(), map[string]string{"gateway": "192.0.2.14"}; !maps.Equal(got, want) {
		t.Errorf("polled = %v, want %v", got, want)
	}
}

// TestConcurrentDeviceWritesLeaveThePollerInStep: whatever the order, the poller ends up polling the stored devices and no others.
func TestConcurrentDeviceWritesLeaveThePollerInStep(t *testing.T) {
	t.Parallel()

	poller := newWorkerPoller()
	s := newTestServer(t)
	s.pollerClient = poller
	names := []string{"a", "b", "c"}

	var writers sync.WaitGroup
	for w := range 4 {
		writers.Go(func() {
			for i := range 6 {
				name, next := names[(w+i)%3], names[(w+2*i+1)%3]
				address := "192.0.2." + itoa(int64(10*w+i+1))
				path := "/api/devices/" + itoa(int64(i%3+1))
				serveDevice(t.Context(), s, http.MethodPost, "/api/devices", deviceBodyAt(name, address))
				serveDevice(t.Context(), s, http.MethodPut, path, deviceBodyAt(next, address))
				s.syncDeviceWithPoller(t.Context(), int64(i%3+1), "test")
				if i%2 == 0 {
					serveDevice(t.Context(), s, http.MethodDelete, path, "")
				}
			}
		})
	}
	writers.Wait()

	devices, err := s.storage.ListDevices(t.Context())
	if err != nil {
		t.Fatalf("ListDevices: %v", err)
	}
	want := map[string]string{}
	for i := range devices {
		want[devices[i].Name] = devices[i].Address
	}
	if got := poller.polled(); !maps.Equal(got, want) {
		t.Errorf("polled = %v, stored %v", got, want)
	}
}
