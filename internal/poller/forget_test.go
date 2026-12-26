// Copyright (c) 2026 Jeremy Hahn
// Copyright (c) 2026 Automate The Things, LLC
//
// This file is part of go-netmon.
//
// go-netmon is dual-licensed:
//
// 1. GNU Affero General Public License v3.0 (AGPL-3.0)
//    See LICENSE file or visit https://www.gnu.org/licenses/agpl-3.0.html
//
// 2. Commercial License
//    Contact licensing@automatethethings.com for commercial licensing options.

package poller

import (
	"context"
	"slices"
	"sync"
	"testing"
)

// forgettingExporter records the devices it was told to forget.
type forgettingExporter struct {
	plainExporter

	mu        sync.Mutex
	forgotten []string
}

func (e *forgettingExporter) ForgetDevice(deviceName string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.forgotten = append(e.forgotten, deviceName)
}

func (e *forgettingExporter) forgottenDevices() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.forgotten)
}

// TestRemoveDeviceForgetsTheExportersDeviceState checks removal evicts the device's friendly names.
func TestRemoveDeviceForgetsTheExportersDeviceState(t *testing.T) {
	t.Parallel()

	exporter := &forgettingExporter{}
	p := NewWithExporter(lifecycleConfig(), nil, exporter)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if err := p.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Stop() })

	for _, name := range []string{"bastion", "kept"} {
		if err := p.AddDevice(ctx, silentDevice(name, silentAgent(t))); err != nil {
			t.Fatalf("AddDevice %s: %v", name, err)
		}
	}

	if err := p.RemoveDevice("bastion"); err != nil {
		t.Fatalf("RemoveDevice: %v", err)
	}

	if got := exporter.forgottenDevices(); !slices.Equal(got, []string{"bastion"}) {
		t.Errorf("exporter told to forget %v, want [bastion]", got)
	}
}
