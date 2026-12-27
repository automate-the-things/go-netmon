package storage

import (
	"errors"
	"testing"
)

// Every "not found" and "not assigned" answer can be checked with errors.Is and
// keeps the text a client sees.
func TestMissingRecordErrors(t *testing.T) {
	const missing = 4242

	ctx := t.Context()
	s := newCatalogStore(t)
	device := mustCreateDevice(t, s, "sw1").ID
	profile := mustCreateProfile(t, s, "switches").ID
	mib := mustCreateMIB(t, s, "IF-MIB").ID

	tests := []struct {
		name string
		call func() error
		want error
		text string
	}{
		{"GetDevice", func() error { _, err := s.GetDevice(ctx, missing); return err },
			ErrDeviceNotFound, "device not found"},
		{"GetDeviceByName", func() error { _, err := s.GetDeviceByName(ctx, "none"); return err },
			ErrDeviceNotFound, "device not found"},
		{"UpdateDevice", func() error {
			return s.UpdateDevice(ctx, &Device{ID: missing, Name: "none", SNMPVersion: pollableVersion})
		}, ErrDeviceNotFound, "device not found"},
		{"DeleteDevice", func() error { return s.DeleteDevice(ctx, missing) },
			ErrDeviceNotFound, "device not found"},
		{"AssignMIBToDevice without the device", func() error { return s.AssignMIBToDevice(ctx, missing, mib) },
			ErrDeviceNotFound, "device not found"},
		{"AssignMIBToDevice without the MIB", func() error { return s.AssignMIBToDevice(ctx, device, missing) },
			ErrMIBNotFound, "MIB not found"},
		{"RemoveMIBFromDevice", func() error { return s.RemoveMIBFromDevice(ctx, device, mib) },
			ErrMIBNotAssignedToDevice, "MIB not assigned to device"},
		{"AssignProfileToDevice without the device", func() error { return s.AssignProfileToDevice(ctx, missing, profile) },
			ErrDeviceNotFound, "device not found"},
		{"AssignProfileToDevice without the profile", func() error { return s.AssignProfileToDevice(ctx, device, missing) },
			ErrProfileNotFound, "profile not found"},
		{"RemoveProfileFromDevice", func() error { return s.RemoveProfileFromDevice(ctx, device, profile) },
			ErrProfileNotAssignedToDevice, "profile not assigned to device"},
		{"GetMIB", func() error { _, err := s.GetMIB(ctx, missing); return err },
			ErrMIBNotFound, "MIB not found"},
		{"GetMIBByName", func() error { _, err := s.GetMIBByName(ctx, "NO-MIB"); return err },
			ErrMIBNotFound, `storage: MIB not found: "NO-MIB"`},
		{"DeleteMIB", func() error { return s.DeleteMIB(ctx, missing) },
			ErrMIBNotFound, "MIB not found"},
		{"UpdateMIBTags", func() error { return s.UpdateMIBTags(ctx, missing, nil) },
			ErrMIBNotFound, "MIB not found"},
		{"GetDeviceProfile", func() error { _, err := s.GetDeviceProfile(ctx, missing); return err },
			ErrProfileNotFound, "device profile not found"},
		{"UpdateDeviceProfile", func() error {
			return s.UpdateDeviceProfile(ctx, &DeviceProfile{ID: missing, Name: "none"})
		}, ErrProfileNotFound, "device profile not found"},
		{"DeleteDeviceProfile", func() error { return s.DeleteDeviceProfile(ctx, missing) },
			ErrProfileNotFound, "device profile not found"},
		{"AssignMIBToProfile without the profile", func() error { return s.AssignMIBToProfile(ctx, missing, mib) },
			ErrProfileNotFound, "profile not found"},
		{"AssignMIBToProfile without the MIB", func() error { return s.AssignMIBToProfile(ctx, profile, missing) },
			ErrMIBNotFound, "MIB not found"},
		{"RemoveMIBFromProfile", func() error { return s.RemoveMIBFromProfile(ctx, profile, mib) },
			ErrMIBNotAssignedToProfile, "MIB not assigned to profile"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call()
			if !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want one that is %q", err, tt.want)
			}
			if err.Error() != tt.text {
				t.Errorf("text = %q, want %q", err, tt.text)
			}
		})
	}
}
