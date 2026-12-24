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
	"net/http"
)

// The FIPS build's /ws route answers 501: RFC 6455's Sec-WebSocket-Accept needs SHA-1, which fips140=only refuses.
func (s *Server) registerWebSocketRoute() {
	s.router.HandleFunc("/ws", s.handleWebSocketUnavailable)
}

func (s *Server) handleWebSocketUnavailable(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotImplemented)
	_, _ = w.Write([]byte(`{"error":"live metric streaming is not available in FIPS builds",` +
		`"reason":"the RFC 6455 handshake requires a SHA-1 digest (Sec-WebSocket-Accept), which is not a FIPS 140-3 approved algorithm",` +
		`"alternative":"poll the REST metric endpoints"}` + "\n"))
}
