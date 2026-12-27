package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/webui/storage"
)

// TestProfileChangesReachThePoller changes a profile over HTTP and expects one
// update for each device that uses it, carrying the module set after the change.
func TestProfileChangesReachThePoller(t *testing.T) {
	ctx := context.Background()

	// Every case starts with core-01 and core-02 on a profile holding IF-MIB,
	// and edge-01 on no profile. HOST-MIB is not in the profile.
	tests := []struct {
		name    string
		request func(profile, ifMIB, hostMIB string) (method, path, body string)
		status  int
		modules []string
		pushed  bool
	}{
		{
			name: "adding a MIB",
			request: func(profile, _, hostMIB string) (string, string, string) {
				return http.MethodPost, "/api/profiles/" + profile + "/mibs", `{"mib_id":` + hostMIB + `}`
			},
			status: http.StatusNoContent, modules: []string{"HOST-MIB", "IF-MIB"}, pushed: true,
		},
		{
			name: "removing a MIB",
			request: func(profile, ifMIB, _ string) (string, string, string) {
				return http.MethodDelete, "/api/profiles/" + profile + "/mibs/" + ifMIB, ""
			},
			status: http.StatusNoContent, pushed: true,
		},
		{
			name: "deleting the profile",
			request: func(profile, _, _ string) (string, string, string) {
				return http.MethodDelete, "/api/profiles/" + profile, ""
			},
			status: http.StatusNoContent, pushed: true,
		},
		{
			name: "a change that fails",
			request: func(profile, _, _ string) (string, string, string) {
				return http.MethodPost, "/api/profiles/" + profile + "/mibs", `{"mib_id":4242}`
			},
			status: http.StatusInternalServerError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, poller := newAssignmentServer(t)
			profileID := mustCreateProfile(t, server.storage, "core")
			ifMIB := mustCreateMIB(t, server.storage, "IF-MIB")
			hostMIB := mustCreateMIB(t, server.storage, "HOST-MIB")
			if err := server.storage.AssignMIBToProfile(ctx, profileID, ifMIB); err != nil {
				t.Fatalf("assign MIB: %v", err)
			}
			for _, name := range []string{"core-01", "core-02"} {
				if err := server.storage.AssignProfileToDevice(ctx, mustCreateDevice(t, server.storage, name), profileID); err != nil {
					t.Fatalf("assign profile: %v", err)
				}
			}
			mustCreateDevice(t, server.storage, "edge-01")

			method, path, body := tt.request(itoa(profileID), itoa(ifMIB), itoa(hostMIB))
			rec := httptest.NewRecorder()
			server.router.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d (body %q)", rec.Code, tt.status, rec.Body.String())
			}

			devices := make([]string, 0, len(poller.updates))
			for _, update := range poller.updates {
				devices = append(devices, update.device)
				if len(update.mibNames) != len(tt.modules) ||
					(len(tt.modules) > 0 && !reflect.DeepEqual(update.mibNames, tt.modules)) {
					t.Errorf("%s was sent modules %v, want %v", update.device, update.mibNames, tt.modules)
				}
			}
			want := []string{}
			if tt.pushed {
				want = []string{"core-01", "core-02"}
			}
			if !reflect.DeepEqual(devices, want) {
				t.Errorf("devices updated = %v, want %v", devices, want)
			}
		})
	}
}

// hangingPoller never answers an update; it returns when the caller gives up.
type hangingPoller struct{ recordingPollerClient }

func (p *hangingPoller) UpdateDevice(
	ctx context.Context, device *storage.Device,
	mibNames []string, filters map[string]config.ModuleFilter,
) error {
	<-ctx.Done()
	return ctx.Err()
}

// TestAProfileChangeAnswersWhileThePollerHangs puts more devices on a profile
// than PollerSyncBudget allows for one after another: the change must still be
// answered inside the connection's write deadline.
func TestAProfileChangeAnswersWhileThePollerHangs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	poller := &hangingPoller{}
	server := newServerWithPoller(t, poller)
	profileID := mustCreateProfile(t, server.storage, "core")
	mibID := mustCreateMIB(t, server.storage, "IF-MIB")
	for _, name := range []string{"core-01", "core-02", "core-03", "core-04"} {
		if err := server.storage.AssignProfileToDevice(ctx, mustCreateDevice(t, server.storage, name), profileID); err != nil {
			t.Fatalf("assign profile: %v", err)
		}
	}

	bounded, cancel := context.WithTimeout(ctx, ServerWriteTimeout)
	defer cancel()
	rec := httptest.NewRecorder()
	server.router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost,
		"/api/profiles/"+itoa(profileID)+"/mibs", strings.NewReader(`{"mib_id":`+itoa(mibID)+`}`)).WithContext(bounded))

	if bounded.Err() != nil {
		t.Fatalf("the request was still running at ServerWriteTimeout (%v)", ServerWriteTimeout)
	}
	if rec.Code != http.StatusNoContent {
		t.Errorf("status = %d, want 204: the change is saved whatever the poller does", rec.Code)
	}
}
