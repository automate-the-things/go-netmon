//go:build !fips

package storage

import "testing"

func TestValidateConfigAcceptsEveryStoredSNMPVersionSpelling(t *testing.T) {
	for _, version := range []string{"1", "v1", "2c", "V2C", "3", "v3"} {
		doc := &Config{
			SchemaVersion: ConfigSchemaVersion,
			Devices: []ConfigDevice{
				{Name: "d", Address: "192.0.2.1", Port: 161, SNMPVersion: version},
			},
		}
		if err := ValidateConfig(doc); err != nil {
			t.Errorf("ValidateConfig rejected snmp_version %q: %v", version, err)
		}
	}
}
