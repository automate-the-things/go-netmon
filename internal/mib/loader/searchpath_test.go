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

package loader

import (
	"path/filepath"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/testsupport"
)

// TestLoaderIgnoresSMIPATH checks the loader searches only its configured paths.
func TestLoaderIgnoresSMIPATH(t *testing.T) {
	t.Setenv("SMIPATH", testsupport.MIBDir("standard"))

	mibLoader, err := New(&config.MIBConfig{
		Paths:       []string{t.TempDir()},
		StoragePath: filepath.Join(t.TempDir(), "mib-storage"),
	})
	if err != nil {
		t.Fatalf("create loader: %v", err)
	}
	t.Cleanup(func() { _ = mibLoader.Close() })

	if err := mibLoader.LoadModule("SNMPv2-MIB"); err == nil {
		t.Error("SNMPv2-MIB loaded from SMIPATH, which is not among the configured paths")
	}
}
