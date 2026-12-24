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

import (
	"slices"
	"strings"
)

// sortByName orders records by their unique name; every list this package returns goes through it.
func sortByName[T any](records []T, name func(T) string) {
	slices.SortFunc(records, func(a, b T) int {
		return strings.Compare(name(a), name(b))
	})
}

// mibName, deviceName and profileName name each record kind for sortByName.
func mibName(m MIB) string { return m.Name }

func deviceName(d Device) string { return d.Name }

func profileName(p DeviceProfile) string { return p.Name }
