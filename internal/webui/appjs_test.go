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

package webui

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// TestAppJS runs the front-end tests in testdata/app_js_test.js against
// static/js/app.js under node. The script prints one ok/FAIL line per case.
func TestAppJS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed; the app.js tests cannot run")
	}

	script := filepath.Join("testdata", "app_js_test.js")
	app := filepath.Join("static", "js", "app.js")

	out, err := exec.Command(node, script, app).CombinedOutput()
	if err != nil {
		t.Fatalf("app.js tests failed: %v\n%s", err, out)
	}
}
