package snmpoid

import "testing"

func TestTrimOIDAndDotOID(t *testing.T) {
	for _, tc := range []struct {
		name    string
		oid     string
		trimmed string
		dotted  string
	}{
		{name: "empty", oid: "", trimmed: "", dotted: "."},
		{name: "no dot", oid: "1.3.6.1", trimmed: "1.3.6.1", dotted: ".1.3.6.1"},
		{name: "one dot", oid: ".1.3.6.1", trimmed: "1.3.6.1", dotted: ".1.3.6.1"},
		{name: "two dots", oid: "..1.3.6.1", trimmed: ".1.3.6.1", dotted: "..1.3.6.1"},
		{name: "space around", oid: " .1.3.6.1 ", trimmed: " .1.3.6.1 ", dotted: ". .1.3.6.1 "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := TrimOID(tc.oid); got != tc.trimmed {
				t.Errorf("TrimOID(%q) = %q, want %q", tc.oid, got, tc.trimmed)
			}
			if got := DotOID(tc.oid); got != tc.dotted {
				t.Errorf("DotOID(%q) = %q, want %q", tc.oid, got, tc.dotted)
			}
		})
	}
}
