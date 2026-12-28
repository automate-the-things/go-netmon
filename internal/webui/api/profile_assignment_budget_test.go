package api

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/webui/storage"
)

// silentPoller never answers an update and records the deadline of each.
type silentPoller struct {
	recordingPollerClient
	deadlines []time.Time
}

func (p *silentPoller) UpdateDevice(
	ctx context.Context, _ *storage.Device, _ []string, _ map[string]config.ModuleFilter,
) error {
	deadline, _ := ctx.Deadline()
	p.deadlines = append(p.deadlines, deadline)
	<-ctx.Done()
	return ctx.Err()
}

// TestAProfileAssignmentStaysWithinTheHandlerBudget: the pushes to all devices of the profile share one budget. The clock is synctest's, so nothing waits.
func TestAProfileAssignmentStaysWithinTheHandlerBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		poller := &silentPoller{}
		s := newServerWithPoller(t, poller)
		profileID := mustCreateProfile(t, s.storage, "core")
		mibID := mustCreateMIB(t, s.storage, "IF-MIB")
		if err := s.storage.AssignMIBToProfile(t.Context(), profileID, mibID); err != nil {
			t.Fatalf("assign MIB: %v", err)
		}
		for _, name := range []string{"core-01", "core-02", "core-03", "core-04"} {
			if err := s.storage.AssignProfileToDevice(t.Context(), mustCreateDevice(t, s.storage, name), profileID); err != nil {
				t.Fatalf("assign profile: %v", err)
			}
		}

		latest := time.Now().Add(HandlerBudget)
		rec := do(t, s, http.MethodPut, assignmentPath("profiles", profileID, mibID), `{"enabled":true}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
		}
		if len(poller.deadlines) < 2 {
			t.Fatalf("%d devices were pushed, want at least 2", len(poller.deadlines))
		}
		for i, deadline := range poller.deadlines {
			if deadline.IsZero() || deadline.After(latest) {
				t.Errorf("push %d has the deadline %v, want one no later than %v", i+1, deadline, latest)
			}
		}
	})
}
