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

//go:build !fips

package snmp

import "github.com/gosnmp/gosnmp"

// HMAC-MD5-96, HMAC-SHA-96 and CBC-DES (RFC 3414 §6, §8), not FIPS 140-3 approved; this file is excluded from the fips build.
func init() {
	authProtocols["MD5"] = gosnmp.MD5
	authProtocols["SHA"] = gosnmp.SHA

	privProtocols["DES"] = gosnmp.DES
}
