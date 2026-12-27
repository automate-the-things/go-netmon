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

func TestImportConfigStoresTheNormalizedCommunityVersion(t *testing.T) {
	checkImportNormalizesVersions(t, map[string]string{
		"V1": "v1", "V2C": "v2c", " 2c ": "2c", "\tV3\n": "v3", "v2c": "v2c",
	})
}

// A device edited away from SNMPv3 in the web UI is stored without its v3
// credentials, and an import does the same.
func TestImportConfigDropsSNMPv3CredentialsWhenADeviceLeavesV3(t *testing.T) {
	for _, version := range []string{"1", "v1", "2c", "v2c"} {
		t.Run(version, func(t *testing.T) {
			store, cleanup := setupTestDB(t)
			defer cleanup()
			if err := store.CreateDevice(t.Context(), v3Fixture()); err != nil {
				t.Fatalf("CreateDevice: %v", err)
			}

			importDeviceEdit(t, store, "edge-v3", func(d *ConfigDevice) {
				d.SNMPVersion, d.Community = version, "public"
			})

			after, err := store.GetDeviceByName(t.Context(), "edge-v3")
			if err != nil {
				t.Fatalf("GetDeviceByName: %v", err)
			}
			checkV3Credentials(t, after, &Device{})
		})
	}
}
