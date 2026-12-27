package storage

import "github.com/jeremyhahn/go-netmon/internal/testsupport"

// An SNMP version this build accepts, in both spellings a device record may
// carry: "2c" and "v2c" in the ordinary build, "3" and "v3" in the FIPS build.
var (
	pollableVersion  = testsupport.PollableAccess().SNMPVersion
	pollableVersionV = "v" + pollableVersion
)
