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
	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/mib"
	"github.com/jeremyhahn/go-netmon/internal/mib/selector"
)

// selectModuleOIDs picks the objects to poll for a device's assigned modules, via selector.Polled.
func selectModuleOIDs(allOIDs []*mib.OIDMetadata, device *config.Device) []*mib.OIDMetadata {
	return selector.Polled(allOIDs, device.Modules, device.ModuleFilters)
}
