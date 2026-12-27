//go:build fips

package snmppolicy

const (
	versionFix = "; configure the device for SNMPv3"
	authFix    = "; configure the device for SHA224, SHA256, SHA384 or SHA512"
	privFix    = "; configure the device for AES, AES192 or AES256"
)

// refusals maps a field and a normalised value to the reason the operator gets.
var refusals = map[string]map[string]string{
	FieldVersion: {
		"1": "SNMPv1 sends its community in clear text and has no FIPS 140-3 approved" +
			" security; FIPS builds of go-netmon do not permit it" + versionFix,
		"2C": "SNMPv2c sends its community in clear text and has no FIPS 140-3 approved" +
			" security; FIPS builds of go-netmon do not permit it" + versionFix,
	},
	FieldAuthProtocol: {
		"MD5": "SNMPv3 HMAC-MD5-96 (RFC 3414 section 6) is not a FIPS 140-3 approved" +
			" algorithm and is absent from FIPS builds of go-netmon" + authFix,
		"SHA": "SNMPv3 \"SHA\" is HMAC-SHA-96, that is SHA-1 (RFC 3414 section 6), which is not a" +
			" FIPS 140-3 approved algorithm and is absent from FIPS builds of go-netmon" + authFix,
	},
	FieldPrivProtocol: {
		"DES": "SNMPv3 CBC-DES (RFC 3414 section 8) is not a FIPS 140-3 approved" +
			" algorithm and is absent from FIPS builds of go-netmon" + privFix,
	},
}
