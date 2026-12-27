package api

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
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
