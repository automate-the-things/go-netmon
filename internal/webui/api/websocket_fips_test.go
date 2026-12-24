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

//go:build fips

package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// A FIPS build answers the WebSocket route with 501 and the reason.
func TestWebSocketRouteDeclaresItselfUnavailable(t *testing.T) {
	s := newTestServer(t)

	rec := do(t, s, http.MethodGet, "/ws", "")

	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNotImplemented)
	}

	var body struct {
		Error       string `json:"error"`
		Reason      string `json:"reason"`
		Alternative string `json:"alternative"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body is not JSON (%v): %s", err, rec.Body.String())
	}
	if !strings.Contains(body.Error, "FIPS") {
		t.Errorf("error does not say this is a FIPS build: %q", body.Error)
	}
	if !strings.Contains(body.Reason, "SHA-1") {
		t.Errorf("reason does not name the primitive: %q", body.Reason)
	}
	if body.Alternative == "" {
		t.Error("no alternative offered; a declared absence should say what to do instead")
	}
}
