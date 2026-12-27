//go:build fips

package storage

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/snmppolicy"
)

func TestFIPSImportListsEveryRefusedDevice(t *testing.T) {
	s, cleanup := setupTestDB(t)
	defer cleanup()
	held := mustCreateDevice(t, s, "held")

	doc := &Config{
		SchemaVersion: ConfigSchemaVersion,
		Devices: []ConfigDevice{
			{Name: "first", Address: "192.0.2.1", Port: 161, SNMPVersion: "v1"},
			{Name: "allowed", Address: "192.0.2.2", Port: 161, SNMPVersion: "v3"},
			{Name: "second", Address: "192.0.2.3", Port: 161, SNMPVersion: "2c"},
		},
	}
	imports := map[string]func() error{
		"plan": func() error {
			_, err := s.PlanImportConfig(t.Context(), doc, nil)
			return err
		},
		"import": func() error {
			_, err := s.ImportConfig(t.Context(), doc)
			return err
		},
	}
	for name, run := range imports {
		t.Run(name, func(t *testing.T) {
			err := run()
			var invalid *ConfigValidationError
			if !errors.As(err, &invalid) {
				t.Fatalf("error = %T (%v), want *ConfigValidationError", err, err)
			}
			refused := make([]string, 0, len(invalid.Problems))
			for _, problem := range invalid.Problems {
				if problem.Field != snmppolicy.FieldVersion || problem.Reason == "" {
					t.Errorf("problem = %+v, want a reason for %s", problem, snmppolicy.FieldVersion)
				}
				refused = append(refused, problem.Subject)
			}
			if want := []string{"first", "second"}; !slices.Equal(refused, want) {
				t.Errorf("refused devices = %v, want %v", refused, want)
			}

			devices, err := s.ListDevices(context.Background())
			if err != nil {
				t.Fatalf("ListDevices: %v", err)
			}
			if len(devices) != 1 || devices[0].Name != held.Name {
				t.Errorf("stored devices = %+v, want only %q", devices, held.Name)
			}
		})
	}
}
