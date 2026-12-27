package builder

import "github.com/jeremyhahn/go-netmon/internal/grafana"

// VariableGenerator generates dashboard variables
type VariableGenerator struct{}

// NewVariableGenerator creates a new variable generator
func NewVariableGenerator() *VariableGenerator {
	return &VariableGenerator{}
}

// GenerateDeviceVariable creates a multi-select device variable
func (vg *VariableGenerator) GenerateDeviceVariable() grafana.Variable {
	// Use label_values(device) to get all devices - simpler and works in Grafana 12.x
	queryStr := "label_values(device)"

	return grafana.Variable{
		Type:  "query",
		Name:  "device",
		Label: "Device",
		DataSource: &grafana.DataSourceRef{
			Type: "prometheus",
			UID:  "prometheus",
		},
		Query: grafana.VariableQuery{
			Query: queryStr,
			RefID: "PrometheusVariableQueryEditor-VariableQuery",
		},
		Multi:      true,
		IncludeAll: true,
		AllValue:   ".*",
		Refresh:    1, // On dashboard load
		Sort:       1, // Alphabetical ascending
		Current:    &grafana.VariableOption{},
	}
}

// GenerateInterfaceVariable creates a variable for interface selection
func (vg *VariableGenerator) GenerateInterfaceVariable() grafana.Variable {
	// Query all interface names - use label_values(ifname) for simplicity
	queryStr := "label_values(ifname)"

	return grafana.Variable{
		Type:  "query",
		Name:  "interface",
		Label: "Interface",
		DataSource: &grafana.DataSourceRef{
			Type: "prometheus",
			UID:  "prometheus",
		},
		Query: grafana.VariableQuery{
			Query: queryStr,
			RefID: "PrometheusVariableQueryEditor-VariableQuery",
		},
		Multi:      true,
		IncludeAll: true,
		AllValue:   ".*",
		Refresh:    1, // On dashboard load
		Sort:       1, // Alphabetical ascending
		Current:    &grafana.VariableOption{},
	}
}
