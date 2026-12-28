// Package builder provides functionality for generating Grafana dashboards
// from SNMP MIB metadata.
//
// The builder package contains components for:
//   - Query generation: Building Prometheus PromQL queries for SNMP metrics
//   - Panel generation: Creating Grafana panels with appropriate configurations
//   - Variable generation: Generating dashboard template variables
//
// # Query Builder
//
// The QueryBuilder constructs Prometheus queries for different OID types. Every
// query names the MIB object, never the OID of one of its instances, and picks
// rows out with label matchers -- see internal/promname:
//
//	qb := builder.NewQueryBuilder(promname.Prefix)
//
//	// For scalar OIDs
//	target := qb.BuildScalarQuery(oid, true)
//
//	// For counters with rate()
//	target := qb.BuildCounterQuery(oid, true, "5m")
//
//	// For table columns
//	target := qb.BuildColumnQuery(oid, true, true)
//
// # Panel Generator
//
// The PanelGenerator creates Grafana panels based on OID metadata:
//
//	pg := builder.NewPanelGenerator(promname.Prefix)
//
//	// Generate panel for scalar OID (auto-detects type)
//	panel, err := pg.GenerateScalarPanel(oid, gridPos)
//
//	// Generate counter panel (time series with rate())
//	panel, err := pg.GenerateCounterPanel(oid, gridPos)
//
//	// Generate gauge/stat panel
//	panel, err := pg.GenerateGaugePanel(oid, gridPos)
//
//	// Generate panels for SNMP table
//	panels, err := pg.GenerateTablePanels(tableInfo, columns, startY)
//
// Panel types are automatically determined based on OID characteristics:
//   - Counter32/Counter64 → TimeSeries with rate()
//   - Gauge32 with percentage → Gauge panel
//   - Gauge32/Integer → Stat panel
//   - String types → Table panel
//
// # Variable Generator
//
// The VariableGenerator creates dashboard template variables:
//
//	vg := builder.NewVariableGenerator()
//
//	// Device selector variable
//	deviceVar := vg.GenerateDeviceVariable()
//
//	// Interface selector variable, for dashboards with table columns
//	interfaceVar := vg.GenerateInterfaceVariable()
//
// # Units and Formatting
//
// The package automatically handles unit conversion and formatting:
//   - Byte counters (ifInOctets) → bits per second (bps)
//   - Packet counters → packets per second (pps)
//   - Percentages → 0-100 range with color thresholds
//   - Temperatures → celsius/fahrenheit
//
// # Example: Complete Dashboard Generation
//
//	// Generate the dashboard of one module in the MIB store
//	b := builder.New(builder.DefaultConfig(), store)
//	spec, err := b.Generate("IF-MIB")
//	if err != nil {
//		return err
//	}
//
//	// Write it for Grafana to load
//	return template.NewWriter(outputDir).WriteSpec(spec, "if-mib.json")
//
// # Grid Layout
//
// Panels are automatically positioned in a grid layout:
//   - 24 units wide (full dashboard width)
//   - 2 panels per row (12 units each)
//   - 8 units tall for time series, stat and gauge panels
//
// Use CalculateGridPos() for automatic positioning:
//
//	gridPos := pg.CalculateGridPos(panelIndex, rowIndex)
package builder
