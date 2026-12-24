//go:build !fips

package config

import (
	"strings"
	"testing"
)

// SNMPv1, v2c and SHA-1 devices exist only in the ordinary build.

func TestLegacyDeviceValidate(t *testing.T) {
	tests := []struct {
		name       string
		device     Device
		errorField string
	}{
		{
			name:   "SNMPv1 with a community",
			device: Device{Name: "test", Address: "203.0.113.1", SNMPVersion: "1", Community: "public"},
		},
		{
			name:   "SNMPv2c with a community",
			device: Device{Name: "test", Address: "203.0.113.1", SNMPVersion: "2c", Community: "public"},
		},
		{
			name:       "SNMPv2c with no community",
			device:     Device{Name: "test", Address: "203.0.113.1", SNMPVersion: "2c"},
			errorField: "community",
		},
		{
			name: "SNMPv2c with a negative poll interval",
			device: Device{Name: "test", Address: "203.0.113.1", SNMPVersion: "2c", Community: "public",
				PollInterval: -1},
			errorField: "poll_interval",
		},
		{
			name: "SNMPv3 with SHA-1 and AES",
			device: Device{Name: "test", Address: "203.0.113.1", SNMPVersion: "3", Username: "admin",
				AuthProtocol: "SHA", AuthPassword: "authpass", PrivProtocol: "AES", PrivPassword: "privpass"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.device.Validate()
			if tt.errorField == "" {
				if err != nil {
					t.Errorf("Validate = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.errorField) {
				t.Errorf("Validate = %v, want an error naming %s", err, tt.errorField)
			}
		})
	}
}

// The example configuration ships an SNMPv2c device and a SHA-1 one.
func TestTheExampleConfigurationLoads(t *testing.T) {
	checkShippedRules(t, "../../config.example.yaml")
}
