package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// TestAWalkWhoseConnectFails: a connect that ends with the walk's context is a timeout, as it is for a device test; any other failure is a failed connect.
func TestAWalkWhoseConnectFails(t *testing.T) {
	ended, cancel := context.WithCancel(t.Context())
	cancel()

	tests := []struct {
		name     string
		ctx      context.Context
		address  string
		timedOut bool
		status   int
		reason   string
	}{
		{"the context has ended", ended, "192.0.2.14", true, http.StatusGatewayTimeout, "did not answer within " + WalkBudget.String()},
		// A name with a space is refused without a DNS query.
		{"the address is not a host", t.Context(), "not a host", false, http.StatusBadGateway, "connect failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newTestServer(t)
			walk := s.performSNMPWalk(tt.ctx, probeForDevice(pollableDevice("bastion", tt.address)), WalkDefaultRoot, 10)

			if walk.Success || walk.Rejected || walk.TimedOut != tt.timedOut {
				t.Errorf("result = %+v, want timed_out %v", walk, tt.timedOut)
			}
			if got := statusForWalk(walk); got != tt.status {
				t.Errorf("status = %d, want %d", got, tt.status)
			}
			if !strings.Contains(walk.Error, tt.reason) {
				t.Errorf("error = %q, want it to contain %q", walk.Error, tt.reason)
			}
			if walk.Duration == "" {
				t.Error("the result has no duration")
			}
		})
	}
}
