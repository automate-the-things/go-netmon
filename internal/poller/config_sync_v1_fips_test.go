//go:build fips

package poller

import (
	"context"
	"testing"
)

// TestASyncedV1DeviceIsRefusedUnderFIPS checks that converting v1 does not let
// it into a FIPS build.
func TestASyncedV1DeviceIsRefusedUnderFIPS(t *testing.T) {
	t.Parallel()

	p := New(lifecycleConfig(), nil)
	t.Cleanup(func() { _ = p.Stop() })

	_ = ApplyConfiguration(context.Background(), p, &ConfigResponse{Devices: []DeviceConfig{{
		Name:         "legacy",
		Address:      silentAgent(t),
		SNMPVersion:  "v1",
		Community:    "public",
		PollInterval: 30,
		Enabled:      true,
	}}})

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.liveWorker("legacy") != nil {
		t.Error("a FIPS build polls an SNMPv1 device")
	}
}
