//go:build !fips

package config

import (
	"errors"
	"testing"
)

func TestValidateSealedTakesTheCommunityFromTheSeal(t *testing.T) {
	// A device whose credentials have been sealed off it has no community
	// field left; whether it has one is the sealer's to say.
	device := &Device{Name: "r1", Address: "198.51.100.101", SNMPVersion: "2c"}

	if err := device.ValidateSealed(true); err != nil {
		t.Errorf("sealed community: %v", err)
	}

	err := device.ValidateSealed(false)
	var verr *ValidationError
	if !errors.As(err, &verr) || verr.Field != "community" {
		t.Errorf("no community anywhere: got %v, want a community ValidationError", err)
	}

	if err := device.Validate(); err == nil {
		t.Error("Validate still reads the community field")
	}
}
