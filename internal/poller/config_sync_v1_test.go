//go:build !fips

package poller

import (
	"context"
	"testing"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/testsupport"
)

// TestASyncedV1DeviceIsPolled follows an SNMPv1 device from the web UI's answer
// to a poll that an agent answers.
func TestASyncedV1DeviceIsPolled(t *testing.T) {
	t.Parallel()

	agent, err := testsupport.NewSNMPAgent(
		testsupport.OctetString(sysDescrOID, "an SNMPv1 device"),
		testsupport.TimeTicks(sysUpTimeOID, 4242),
		testsupport.OctetString(sysNameOID, "legacy"),
	)
	if err != nil {
		t.Fatalf("start snmp agent: %v", err)
	}
	t.Cleanup(func() { _ = agent.Close() })

	p := New(lifecycleConfig(), nil)
	t.Cleanup(func() { _ = p.Stop() })

	if err := ApplyConfiguration(context.Background(), p, &ConfigResponse{Devices: []DeviceConfig{{
		Name:         "legacy",
		Address:      agent.Addr(),
		SNMPVersion:  "v1",
		Community:    "public",
		PollInterval: 30,
		Enabled:      true,
	}}}); err != nil {
		t.Fatalf("ApplyConfiguration: %v", err)
	}

	result := awaitPollResults(t, p, []string{"legacy"}, 10*time.Second)["legacy"]
	if result.Error != nil {
		t.Fatalf("the poll failed: %v", result.Error)
	}
	if got := sysNameFrom(t, result); got != "legacy" {
		t.Errorf("sysName = %q, want legacy", got)
	}
}
