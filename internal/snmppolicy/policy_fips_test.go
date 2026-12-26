//go:build fips

package snmppolicy

import (
	"errors"
	"strings"
	"testing"
)

func TestFIPSPolicyRefuses(t *testing.T) {
	tests := []struct {
		name                string
		version, auth, priv string
		field, value        string
	}{
		{"v1", "1", "", "", "snmp_version", "1"},
		{"v1 with its prefix", "v1", "", "", "snmp_version", "v1"},
		{"v2c", "2c", "", "", "snmp_version", "2c"},
		{"v2c with its prefix", "v2c", "", "", "snmp_version", "v2c"},
		{"v2c in capitals", "V2C", "", "", "snmp_version", "V2C"},
		{"MD5", "3", "MD5", "", "auth_protocol", "MD5"},
		{"MD5 in lower case", "3", "md5", "", "auth_protocol", "md5"},
		{"SHA-1", "3", "SHA", "AES", "auth_protocol", "SHA"},
		{"SHA-1 padded", "v3", " sha ", "", "auth_protocol", " sha "},
		{"DES", "3", "SHA256", "DES", "priv_protocol", "DES"},
		{"DES in lower case", "3", "SHA256", "des", "priv_protocol", "des"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Check(tt.version, tt.auth, tt.priv)

			var refused *RefusedError
			if !errors.As(err, &refused) {
				t.Fatalf("Check = %T (%v), want *RefusedError", err, err)
			}
			if refused.Field != tt.field || refused.Value != tt.value {
				t.Errorf("refused %s %q, want %s %q", refused.Field, refused.Value, tt.field, tt.value)
			}
			if !strings.Contains(err.Error(), tt.field) {
				t.Errorf("the message does not name %s: %q", tt.field, err)
			}
			if !strings.Contains(refused.Reason, "FIPS 140-3") {
				t.Errorf("the reason does not name the standard: %q", refused.Reason)
			}
		})
	}
}

func TestFIPSPolicyAllowsApprovedV3(t *testing.T) {
	for _, version := range []string{"3", "v3"} {
		for _, auth := range []string{"SHA224", "SHA256", "sha384", "SHA512"} {
			for _, priv := range []string{"", "AES", "AES128", "aes192", "AES256", "AES192C", "AES256C"} {
				if err := Check(version, auth, priv); err != nil {
					t.Errorf("Check(%q, %q, %q) = %v, want nil", version, auth, priv, err)
				}
			}
		}
	}
}
