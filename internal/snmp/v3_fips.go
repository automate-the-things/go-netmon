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

package snmp

// The fips build omits MD5, SHA-1 and DES and says so when a device is configured for one.
func init() {
	const authFix = "; configure the device for SHA224, SHA256, SHA384 or SHA512"
	const privFix = "; configure the device for AES, AES192 or AES256"

	omittedProtocols["MD5"] = "SNMPv3 HMAC-MD5-96 (RFC 3414 section 6) is not a FIPS 140-3 approved" +
		" algorithm and is absent from FIPS builds of go-netmon" + authFix
	omittedProtocols["SHA"] = "SNMPv3 \"SHA\" is HMAC-SHA-96, that is SHA-1 (RFC 3414 section 6), which is not a" +
		" FIPS 140-3 approved algorithm and is absent from FIPS builds of go-netmon" + authFix
	omittedProtocols["DES"] = "SNMPv3 CBC-DES (RFC 3414 section 8) is not a FIPS 140-3 approved" +
		" algorithm and is absent from FIPS builds of go-netmon" + privFix
}
