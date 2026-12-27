// Package snmppolicy decides which SNMP versions and SNMPv3 protocols this
// build permits. The fips build tag selects the policy.
package snmppolicy

import (
	"strconv"
	"strings"
)

// The device settings the policy covers, as they are named in the configuration file and the API.
const (
	FieldVersion      = "snmp_version"
	FieldAuthProtocol = "auth_protocol"
	FieldPrivProtocol = "priv_protocol"
)

// RefusedError reports a device setting this build does not permit.
type RefusedError struct {
	Field  string
	Value  string
	Reason string
}

func (e *RefusedError) Error() string {
	return e.Field + " " + strconv.Quote(e.Value) + " is refused: " + e.Reason
}

// Check returns a *RefusedError for the first setting this build does not
// permit. An unknown value is not refused here: the caller validates it.
func Check(version, authProtocol, privProtocol string) error {
	settings := [...]struct{ field, value string }{
		{FieldVersion, version},
		{FieldAuthProtocol, authProtocol},
		{FieldPrivProtocol, privProtocol},
	}
	for _, s := range settings {
		if reason, refused := Refusal(s.field, s.value); refused {
			return &RefusedError{Field: s.field, Value: s.value, Reason: reason}
		}
	}
	return nil
}

// Refusal returns why this build refuses a value of a field, and whether it
// does. A version may be spelled "2c" or "v2c"; case and padding are ignored.
func Refusal(field, value string) (string, bool) {
	key := strings.ToUpper(strings.TrimSpace(value))
	if field == FieldVersion {
		key = strings.TrimPrefix(key, "V")
	}
	reason, refused := refusals[field][key]
	return reason, refused
}
