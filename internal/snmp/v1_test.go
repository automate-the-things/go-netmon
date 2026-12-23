package snmp

import (
	"errors"
	"strings"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/config"
)

// SNMPv1 is what a good deal of embedded equipment offers and some of it offers
// nothing else — the KVM this was written for answers v1 and v3 and not v2c.
// Until this, a v1 device was refused at connect time with "unsupported SNMP
// version", so it could be configured in the web UI and never polled.

// TestUnsupportedVersionIsRefused checks config validation refuses the version and names the supported set.
func TestUnsupportedVersionIsRefused(t *testing.T) {
	for _, version := range []string{"", "2", "v1", "4", "nonsense"} {
		_, err := NewClient(&config.Device{
			Name: "bad", Address: "127.0.0.1:161", SNMPVersion: version, Community: "public",
		}, agentTimeout, 0)

		if err == nil {
			t.Errorf("version %q was accepted", version)
			continue
		}

		var invalid *config.ValidationError
		if !errors.As(err, &invalid) {
			t.Errorf("version %q gave %T (%v), want a *config.ValidationError", version, err, err)
			continue
		}
		if !strings.Contains(err.Error(), "'1'") {
			t.Errorf("the refusal of %q does not say v1 is supported: %v", version, err)
		}
	}
}

// TestUnsupportedVersionErrorReads pins the defensive error's own wording, since
// nothing else reaches it.
func TestUnsupportedVersionErrorReads(t *testing.T) {
	err := &UnsupportedVersionError{Version: "4"}

	for _, want := range []string{`"4"`, `"1"`, `"2c"`, `"3"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %s", err, want)
		}
	}
}
