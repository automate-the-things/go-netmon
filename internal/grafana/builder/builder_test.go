package builder

import (
	"maps"
	"slices"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/mib"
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
