package builder

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/grafana/template"
	"github.com/jeremyhahn/go-netmon/internal/mib"
	"github.com/jeremyhahn/go-netmon/internal/mib/storage"
)

// TestBuilder_GenerateAll_QueriesOwnMetrics checks each module's dashboard
// queries that module's metrics and no other's, with the device and interface
// variables its queries use.
func TestBuilder_GenerateAll_QueriesOwnMetrics(t *testing.T) {
	const (
		alphaColumn = "1.3.6.1.4.1.1.2.1.1"
		betaColumn  = "1.3.6.1.4.1.2.2.1.1"
	)

	store := newTestStore(t)
	storeModule(t, store, "ALPHA-MIB",
		&mib.OIDMetadata{OID: "1.3.6.1.4.1.1.1", Name: "alphaLoad", Type: "Gauge32", IsScalar: true, Pollable: true},
		&mib.OIDMetadata{OID: alphaColumn, Name: "alphaInOctets", Type: "Counter32", IsColumn: true, Pollable: true},
	)
	storeModule(t, store, "BETA-MIB",
		&mib.OIDMetadata{OID: "1.3.6.1.4.1.2.1", Name: "betaRequests", Type: "Counter32", IsScalar: true, Pollable: true},
		&mib.OIDMetadata{OID: betaColumn, Name: "betaDepth", Type: "Gauge32", IsColumn: true, Pollable: true},
	)
	for _, table := range []*mib.TableInfo{
		{OID: "1.3.6.1.4.1.1.2", Name: "alphaTable", Module: "ALPHA-MIB", Columns: []string{alphaColumn}},
		{OID: "1.3.6.1.4.1.2.2", Name: "betaTable", Module: "BETA-MIB", Columns: []string{betaColumn}},
	} {
		if err := store.StoreTable(table); err != nil {
			t.Fatalf("store table %s: %v", table.Name, err)
		}
	}

	specs, failures, err := New(nil, store).GenerateAll()
	if err != nil {
		t.Fatalf("GenerateAll() error = %v", err)
	}
	if len(failures) != 0 {
		t.Errorf("GenerateAll() failures = %v, want none", failures)
	}

	wantQueries := map[string][]string{
		"ALPHA-MIB": {
			`snmp_alphaLoad{device=~"$device"}`,
			`(rate(snmp_alphaInOctets{device=~"$device",ifname=~"$interface"}[5m])) * 8`,
		},
		"BETA-MIB": {
			`rate(snmp_betaRequests{device=~"$device"}[5m])`,
			`snmp_betaDepth{device=~"$device",ifname=~"$interface"}`,
		},
	}
	wantVariables := map[string]string{
		"device":    "label_values(device)",
		"interface": "label_values(ifname)",
	}

	if len(specs) != len(wantQueries) {
		t.Errorf("GenerateAll() returned %d dashboards, want %d", len(specs), len(wantQueries))
	}
	for _, spec := range specs {
		var queries []string
		for i := range spec.Panels {
			for _, target := range spec.Panels[i].Targets {
				queries = append(queries, target.Expr)
			}
		}
		if want := wantQueries[spec.Module.Name]; !slices.Equal(queries, want) {
			t.Errorf("%s queries = %q, want %q", spec.Module.Name, queries, want)
		}
		if got := variableQueries(spec.Variables); !maps.Equal(got, wantVariables) {
			t.Errorf("%s variables = %q, want %q", spec.Module.Name, got, wantVariables)
		}
	}
}

// TestBuilder_Generate_SameOutputEachTime checks a module gives the same
// dashboard each time, from a new builder and from one that is used again.
func TestBuilder_Generate_SameOutputEachTime(t *testing.T) {
	const runs = 50

	store := newTestStore(t)
	moduleName, wantTables := storeOrderModule(t, store)

	generate := func(b *Builder) (spec *template.Spec, output string) {
		t.Helper()
		spec, err := b.Generate(moduleName)
		if err != nil {
			t.Fatalf("Generate() error = %v", err)
		}
		data, err := json.Marshal(spec)
		if err != nil {
			t.Fatalf("marshal the dashboard: %v", err)
		}
		return spec, string(data)
	}

	reused := New(nil, store)
	spec, want := generate(reused)

	var tables []string
	for i := range spec.Panels {
		if name, _, ok := strings.Cut(spec.Panels[i].Title, " - "); ok {
			tables = append(tables, name)
		}
	}
	if got := slices.Compact(tables); !slices.Equal(got, wantTables) {
		t.Errorf("tables = %q, want %q", got, wantTables)
	}

	for run := 2; run <= runs; run++ {
		if _, got := generate(New(nil, store)); got != want {
			t.Fatalf("run %d with a new builder gives another dashboard", run)
		}
		if _, got := generate(reused); got != want {
			t.Fatalf("run %d with the same builder gives another dashboard", run)
		}
	}
}

// TestBuilder_Generate_SameFileEachTime checks the Grafana JSON file that
// mib-importer writes for a module has the same bytes each time.
func TestBuilder_Generate_SameFileEachTime(t *testing.T) {
	const runs = 50

	store := newTestStore(t)
	moduleName, _ := storeOrderModule(t, store)

	var want []byte
	for run := 1; run <= runs; run++ {
		spec, err := New(nil, store).Generate(moduleName)
		if err != nil {
			t.Fatalf("Generate() error = %v", err)
		}
		outputDir := t.TempDir()
		if err := template.NewWriter(outputDir).WriteSpec(spec, "order-mib.json"); err != nil {
			t.Fatalf("WriteSpec() error = %v", err)
		}
		got, err := os.ReadFile(filepath.Join(outputDir, "order-mib.json"))
		if err != nil {
			t.Fatalf("read the dashboard: %v", err)
		}
		if run == 1 {
			want = got
			continue
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("run %d writes another file than run 1", run)
		}
	}
}

// storeOrderModule stores a module with scalars and six tables, and returns
// its name and the names of its tables in the order they are shown.
func storeOrderModule(t *testing.T, store *storage.Storage) (moduleName string, tables []string) {
	t.Helper()
	moduleName = "ORDER-MIB"

	oids := []*mib.OIDMetadata{
		{OID: "1.3.6.1.4.1.9.1", Name: "orderLoad", Type: "Gauge32", IsScalar: true, Pollable: true},
		{OID: "1.3.6.1.4.1.9.2", Name: "orderRequests", Type: "Counter32", IsScalar: true, Pollable: true},
	}
	for i := 1; i <= 6; i++ {
		tableOID := fmt.Sprintf("1.3.6.1.4.1.9.%d", 10+i)
		table := &mib.TableInfo{OID: tableOID, Name: fmt.Sprintf("order%dTable", i), Module: moduleName}
		tables = append(tables, table.Name)
		for j, columnType := range []string{"Counter32", "Counter32", "Gauge32", "Gauge32", "OctetString", "OctetString"} {
			column := &mib.OIDMetadata{
				OID:      fmt.Sprintf("%s.1.%d", tableOID, j+1),
				Name:     fmt.Sprintf("order%dColumn%d", i, j+1),
				Type:     columnType,
				IsColumn: true,
				Pollable: true,
			}
			table.Columns = append(table.Columns, column.OID)
			oids = append(oids, column)
		}
		if err := store.StoreTable(table); err != nil {
			t.Fatalf("store table %s: %v", table.Name, err)
		}
	}
	storeModule(t, store, moduleName, oids...)

	return moduleName, tables
}
