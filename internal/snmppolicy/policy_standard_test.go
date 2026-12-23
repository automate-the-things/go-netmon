//go:build !fips

package snmppolicy

import "testing"

func TestStandardPolicyRefusesNothing(t *testing.T) {
	for _, version := range []string{"1", "v1", "2c", "v2c", "3", "v3"} {
		for _, auth := range []string{"", "MD5", "SHA", "SHA256"} {
			for _, priv := range []string{"", "DES", "AES"} {
				if err := Check(version, auth, priv); err != nil {
					t.Errorf("Check(%q, %q, %q) = %v, want nil", version, auth, priv, err)
				}
			}
		}
	}
}
