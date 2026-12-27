//go:build fips

package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/snmppolicy"
)

// One refused device stops the process from starting, and the error says which.
func TestFIPSConfigWithV2cTargetFailsClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := `
prometheus:
  remote_write_url: "http://prometheus:9090/api/v1/write"
devices:
  - name: "approved-01"
    address: "203.0.113.1"
` + pollableYAML() + `    enabled: true
  - name: "legacy-02"
    address: "203.0.113.2"
    snmp_version: "2c"
    community: "public"
    enabled: true
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := loadFile(t, path)
	if cfg != nil {
		t.Error("LoadWithOverrides returned a configuration as well as refusing it")
	}
	var refused *snmppolicy.RefusedError
	if !errors.As(err, &refused) {
		t.Fatalf("LoadWithOverrides = %T (%v), want *snmppolicy.RefusedError", err, err)
	}
	if refused.Field != snmppolicy.FieldVersion || refused.Value != "2c" {
		t.Errorf("refused %s %q, want %s %q", refused.Field, refused.Value, snmppolicy.FieldVersion, "2c")
	}
	if !strings.Contains(err.Error(), "legacy-02") {
		t.Errorf("the error does not name the device: %v", err)
	}
}

func TestFIPSDeviceWithLegacyProtocolIsRefused(t *testing.T) {
	tests := []struct {
		auth, priv string
		field      string
		value      string
	}{
		{"MD5", "", snmppolicy.FieldAuthProtocol, "MD5"},
		{"SHA", "", snmppolicy.FieldAuthProtocol, "SHA"},
		{"SHA", "AES", snmppolicy.FieldAuthProtocol, "SHA"},
		{"SHA256", "DES", snmppolicy.FieldPrivProtocol, "DES"},
	}

	for _, tt := range tests {
		t.Run(tt.auth+"/"+tt.priv, func(t *testing.T) {
			device := Device{
				Name: "test", Address: "203.0.113.1", SNMPVersion: "3", Username: "admin",
				AuthProtocol: tt.auth, AuthPassword: "authentication",
				PrivProtocol: tt.priv, PrivPassword: "encryption",
			}

			var refused *snmppolicy.RefusedError
			if err := device.Validate(); !errors.As(err, &refused) {
				t.Fatalf("Validate = %T (%v), want *snmppolicy.RefusedError", err, err)
			}
			if refused.Field != tt.field || refused.Value != tt.value {
				t.Errorf("refused %s %q, want %s %q", refused.Field, refused.Value, tt.field, tt.value)
			}
		})
	}
}
