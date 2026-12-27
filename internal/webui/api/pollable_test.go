package api

import (
	"github.com/jeremyhahn/go-netmon/internal/testsupport"
	"github.com/jeremyhahn/go-netmon/internal/webui/storage"
)

// An SNMP version this build accepts, in both spellings a device record may
// carry: "2c" and "v2c" in the ordinary build, "3" and "v3" in the FIPS build.
var (
	pollableVersion  = testsupport.PollableAccess().SNMPVersion
	pollableVersionV = "v" + pollableVersion
)

// pollableDevice is a device record with SNMP settings this build accepts and
// can send a request with.
func pollableDevice(name, address string) *storage.Device {
	access := testsupport.PollableAccess()
	return &storage.Device{
		Name:         name,
		Address:      address,
		SNMPVersion:  pollableVersionV,
		Community:    access.Community,
		Username:     access.Username,
		AuthProtocol: access.AuthProtocol,
		AuthPassword: access.AuthPassword,
		PrivProtocol: access.PrivProtocol,
		PrivPassword: access.PrivPassword,
	}
}
