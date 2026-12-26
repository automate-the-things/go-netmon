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

// Command netmon is the command-line interface to go-netmon.
//
// It manages devices, profiles and MIBs, and displays live metrics, through
// the same management API the web UI uses.
package main

import (
	"os"

	"github.com/jeremyhahn/go-netmon/internal/cli"
)

// Build metadata, set via -ldflags at build time.
var (
	version   = "dev"
	gitCommit = "unknown"
	buildDate = "unknown"
)

func main() {
	os.Exit(cli.Execute(version, gitCommit, buildDate))
}
