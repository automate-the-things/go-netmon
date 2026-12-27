//go:build fips

package poller

import (
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/config"
)

// A refused device in a synced configuration is left out and the rest are polled.
func TestFIPSSyncSkipsRefusedDevice(t *testing.T) {
	cfg := getTestConfig(t)
	cfg.Devices = []config.Device{}
	p := New(cfg, nil)
	if err := p.Start(t.Context()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop() })

	synced := &ConfigResponse{Devices: []DeviceConfig{
		{
			Name: "legacy", Address: unreachableSNMPAddress(t), SNMPVersion: "v2c", Community: "public",
			PollInterval: 30, Enabled: true, Profile: "default",
		},
		pollableDeviceConfig("approved", unreachableSNMPAddress(t), nil),
	}}
	if err := ApplyConfiguration(t.Context(), p, synced); err != nil {
		t.Fatalf("ApplyConfiguration: %v", err)
	}

	held := p.GetWorkerStatus()
	if _, ok := held["approved"]; !ok || len(held) != 1 {
		t.Errorf("the poller holds %d devices, want only the SNMPv3 one: %v", len(held), held)
	}
}
