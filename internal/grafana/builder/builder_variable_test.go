package builder

import (
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/grafana"
	"github.com/jeremyhahn/go-netmon/internal/grafana/template"
	"github.com/jeremyhahn/go-netmon/internal/mib"
	"github.com/jeremyhahn/go-netmon/internal/mib/storage"
)

// newTestStore opens an empty MIB store that closes with the test.
func newTestStore(t *testing.T) *storage.Storage {
	t.Helper()

	store, err := storage.New(filepath.Join(t.TempDir(), "store"))
	if err != nil {
		t.Fatalf("open the store: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close the store: %v", err)
		}
	})
	return store
}

// storeModule records a module and its objects, each current and readable.
func storeModule(t *testing.T, store *storage.Storage, name string, oids ...*mib.OIDMetadata) {
	t.Helper()

	if err := store.StoreModule(&mib.ModuleInfo{Name: name, OIDCount: len(oids)}); err != nil {
		t.Fatalf("store module %s: %v", name, err)
	}
	for _, oid := range oids {
		oid.Module, oid.Status, oid.Access = name, "current", "read-only"
		if err := store.StoreOID(oid); err != nil {
			t.Fatalf("store object %s: %v", oid.Name, err)
		}
	}
}

// variableQueries maps each variable's name to its query.
func variableQueries(vars []template.Variable) map[string]string {
	queries := make(map[string]string, len(vars))
	for _, v := range vars {
		queries[v.Name] = v.Query
	}
	return queries
}

// TestBuilder_Generate_VariableQueries checks the device and interface
// variables carry their query in the dashboard and in its JSON.
func TestBuilder_Generate_VariableQueries(t *testing.T) {
	const columnOID = "1.3.6.1.2.1.2.2.1.10"

	store := newTestStore(t)
	storeModule(t, store, "TEST-MIB",
		&mib.OIDMetadata{
			OID: "1.3.6.1.2.1.2.1", Name: "ifNumber", Type: "Integer32",
			IsScalar: true, Pollable: true,
		},
		&mib.OIDMetadata{
			OID: columnOID, Name: "ifInOctets", Type: "Counter32",
			IsColumn: true, Pollable: true,
		},
	)
	if err := store.StoreTable(&mib.TableInfo{
		OID: "1.3.6.1.2.1.2.2", Name: "ifTable", Module: "TEST-MIB", Columns: []string{columnOID},
	}); err != nil {
		t.Fatalf("store the table: %v", err)
	}

	spec, err := New(nil, store).Generate("TEST-MIB")
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}

	dashboard, err := spec.ToGrafanaDashboard()
	if err != nil {
		t.Fatalf("ToGrafanaDashboard() error = %v", err)
	}
	data, err := json.Marshal(dashboard)
	if err != nil {
		t.Fatalf("marshal the dashboard: %v", err)
	}
	var decoded struct {
		Templating struct {
			List []template.Variable `json:"list"`
		} `json:"templating"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal the dashboard: %v", err)
	}

	want := map[string]string{
		"device":    "label_values(device)",
		"interface": "label_values(ifname)",
	}
	for source, got := range map[string]map[string]string{
		"dashboard": variableQueries(spec.Variables),
		"JSON":      variableQueries(decoded.Templating.List),
	} {
		for name, query := range want {
			if got[name] != query {
				t.Errorf("%s: variable %s has query %q, want %q", source, name, got[name], query)
			}
		}
	}
}

// TestBuilder_convertToTemplateVariable_Query checks each form a query can take.
func TestBuilder_convertToTemplateVariable_Query(t *testing.T) {
	tests := []struct {
		name  string
		query interface{}
		want  string
	}{
		{"value", grafana.VariableQuery{Query: "q"}, "q"},
		{"pointer", &grafana.VariableQuery{Query: "q"}, "q"},
		{"nil pointer", (*grafana.VariableQuery)(nil), ""},
		{"string", "q", "q"},
		{"map", map[string]interface{}{"query": "q"}, "q"},
		{"none", nil, ""},
	}

	b := New(nil, nil)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := b.convertToTemplateVariable(grafana.Variable{Name: "v", Query: tt.query})
			if got.Query != tt.want {
				t.Errorf("Query = %q, want %q", got.Query, tt.want)
			}
		})
	}
}

// TestBuilder_GenerateAll_ReportsFailures checks the modules without a
// dashboard are named, and the ones that worked are still returned.
func TestBuilder_GenerateAll_ReportsFailures(t *testing.T) {
	store := newTestStore(t)
	storeModule(t, store, "EMPTY-MIB")
	storeModule(t, store, "GOOD-MIB", &mib.OIDMetadata{
		OID: "1.3.6.1.4.1.1", Name: "good", Type: "Integer32", IsScalar: true, Pollable: true,
	})
	// A record without a name fails the dashboard's own validation.
	storeModule(t, store, "")

	specs, failures, err := New(nil, store).GenerateAll()
	if err != nil {
		t.Fatalf("GenerateAll() error = %v", err)
	}
	if len(specs) != 1 || specs[0].Module.Name != "GOOD-MIB" {
		t.Errorf("GenerateAll() returned %d dashboards, want only GOOD-MIB", len(specs))
	}

	nothingToShow := make(map[string]bool, len(failures))
	for _, failure := range failures {
		nothingToShow[failure.Module] = errors.Is(failure, ErrNothingToShow)
	}
	want := map[string]bool{"EMPTY-MIB": true, "": false}
	if !maps.Equal(nothingToShow, want) {
		t.Errorf("failed modules = %v, want %v", nothingToShow, want)
	}
}
