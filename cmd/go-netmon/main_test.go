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

package main

import "testing"

// TestDashboardPath pins both halves of the contract the native deployment
// depends on: the container default is unchanged, so the image keeps working,
// and DASHBOARD_PATH relocates the directory, so a host install can write
// somewhere that exists.
func TestDashboardPath(t *testing.T) {
	tests := []struct {
		name string
		env  string
		want string
	}{
		{"unset falls back to the container mount point", "", "/app/dashboards"},
		{"set relocates the directory", "/var/lib/go-netmon/dashboards", "/var/lib/go-netmon/dashboards"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DASHBOARD_PATH", tt.env)
			if got := dashboardPath(); got != tt.want {
				t.Errorf("dashboardPath() = %q, want %q", got, tt.want)
			}
		})
	}
}
