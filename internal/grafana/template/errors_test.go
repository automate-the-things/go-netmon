package template

import (
	"errors"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/mib"
)

// TestSharedErrors checks each check that shares a reason reports it, with an
// unchanged text.
func TestSharedErrors(t *testing.T) {
	unnamed := []Variable{{}}
	dashboard := &Dashboard{
		UID: "uid", Title: "title", SchemaVersion: 39,
		Templating: &Templating{List: unnamed}, Time: &TimeRange{},
	}
	_, noModule := (&Spec{}).ToGrafanaDashboard()

	tests := []struct {
		name string
		err  error
		want error
		text string
	}{
		{"convert without a module", noModule, errModuleRequired, "module is required"},
		{"validate a spec without a module", (&Spec{}).Validate(), errModuleRequired, "module is required"},
		{"spec variable without a name", (&Spec{Module: &mib.ModuleInfo{Name: "M"}, Variables: unnamed}).Validate(),
			errVariableNameRequired, "variable name is required"},
		{"dashboard variable without a name", New().Validate(dashboard), errVariableNameRequired, "variable name is required"},
		{"validate no dashboard", New().Validate(nil), errDashboardNil, "dashboard is nil"},
		{"write no dashboard", NewWriter(t.TempDir()).Write(nil, "f.json"), errDashboardNil, "dashboard is nil"},
		{"write a spec without a module", NewWriter(t.TempDir()).WriteSpec(&Spec{}, "f.json"),
			errModuleRequired, "failed to convert spec: module is required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !errors.Is(tt.err, tt.want) {
				t.Fatalf("error = %v, want %v", tt.err, tt.want)
			}
			if tt.err.Error() != tt.text {
				t.Errorf("text = %q, want %q", tt.err.Error(), tt.text)
			}
		})
	}
}
