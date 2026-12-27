// Package snmpoid converts between the two ways a numeric OID is written: with
// a leading dot and without one. It imports nothing from this repository, so
// every package can use it.
package snmpoid

import "strings"

// TrimOID returns oid without its leading dot. It removes one dot only and
// leaves surrounding space alone.
func TrimOID(oid string) string {
	return strings.TrimPrefix(oid, ".")
}

// DotOID returns oid with a leading dot, adding one when it has none.
func DotOID(oid string) string {
	if strings.HasPrefix(oid, ".") {
		return oid
	}
	return "." + oid
}
