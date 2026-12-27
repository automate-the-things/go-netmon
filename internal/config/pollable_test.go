package config

import (
	"fmt"

	"github.com/jeremyhahn/go-netmon/internal/testsupport"
)

// pollableYAML is the SNMP settings of a device this build accepts, as lines of
// an entry under "devices:".
func pollableYAML() string {
	access := testsupport.PollableAccess()
	return fmt.Sprintf(`    snmp_version: %q
    community: %q
    username: %q
    auth_protocol: %q
    auth_password: %q
    priv_protocol: %q
    priv_password: %q
`, access.SNMPVersion, access.Community, access.Username,
		access.AuthProtocol, access.AuthPassword, access.PrivProtocol, access.PrivPassword)
}
