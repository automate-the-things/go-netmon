package builder

import (
	"strings"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/grafana"
)

func TestVariableGenerator_GenerateDeviceVariable(t *testing.T) {
	vg := NewVariableGenerator()

	tests := []struct {
		name      string
		wantName  string
		wantMulti bool
		wantAll   bool
	}{
		{
			name:      "standard device variable",
			wantName:  "device",
			wantMulti: true,
			wantAll:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := vg.GenerateDeviceVariable()

			if v.Name != tt.wantName {
				t.Errorf("GenerateDeviceVariable() Name = %v, want %v", v.Name, tt.wantName)
			}

			if v.Multi != tt.wantMulti {
				t.Errorf("GenerateDeviceVariable() Multi = %v, want %v", v.Multi, tt.wantMulti)
			}

			if v.IncludeAll != tt.wantAll {
				t.Errorf("GenerateDeviceVariable() IncludeAll = %v, want %v", v.IncludeAll, tt.wantAll)
			}

			if v.Type != "query" {
				t.Errorf("GenerateDeviceVariable() Type = %v, want query", v.Type)
			}

			// GenerateDeviceVariable emits the Grafana 12.x variable query
			// object (grafana.VariableQuery), not a bare string.
			query, ok := v.Query.(grafana.VariableQuery)
			if !ok {
				t.Error("GenerateDeviceVariable() Query is not a grafana.VariableQuery")
			} else if !strings.Contains(query.Query, "label_values") {
				t.Errorf("GenerateDeviceVariable() Query.Query = %v, want to contain label_values", query.Query)
			}

			if v.DataSource == nil {
				t.Error("GenerateDeviceVariable() DataSource is nil")
			} else if v.DataSource.Type != "prometheus" {
				t.Errorf("GenerateDeviceVariable() DataSource.Type = %v, want prometheus", v.DataSource.Type)
			}
		})
	}
}

// Benchmark tests
func BenchmarkVariableGenerator_GenerateDeviceVariable(b *testing.B) {
	vg := NewVariableGenerator()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = vg.GenerateDeviceVariable()
	}
}
