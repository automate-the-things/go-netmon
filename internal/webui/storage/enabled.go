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

package storage

// EnabledOf reports whether d is to be polled. A device that does not say is
// enabled, which is every device stored before the field existed; a nil device
// is not.
func EnabledOf(d *Device) bool {
	if d == nil {
		return false
	}
	return d.Enabled == nil || *d.Enabled
}
