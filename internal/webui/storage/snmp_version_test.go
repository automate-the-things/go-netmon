package storage

import (
	"errors"
	"testing"
)

func TestParseSNMPVersion(t *testing.T) {
	t.Parallel()

	for sent, want := range map[string]string{
		"v2c": "v2c", "V2C": "v2c", " v2c ": "v2c", " V3 ": "v3", "2C": "2c", "1": "1",
	} {
		if got, err := ParseSNMPVersion(sent); err != nil || got != want {
			t.Errorf("ParseSNMPVersion(%q) = %q, %v, want %q", sent, got, err, want)
		}
	}

	for _, sent := range []string{"v4", "", " ", "v 2c"} {
		var unsupported *UnsupportedSNMPVersionError
		if got, err := ParseSNMPVersion(sent); !errors.As(err, &unsupported) || unsupported.Version != sent {
			t.Errorf("ParseSNMPVersion(%q) = %q, %v, want an UnsupportedSNMPVersionError for it", sent, got, err)
		}
	}
}
