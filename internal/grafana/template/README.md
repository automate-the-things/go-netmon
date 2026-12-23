# Grafana template package

> **Status: REFERENCE** · Last verified: 2026-12-23
> Turns a dashboard specification into Grafana dashboard JSON, checks it and writes it to disk.

The dashboard builder (`internal/grafana/builder`), the poller and
`mib-importer dashboard` use this package. What the dashboards contain and how
Grafana loads them is in
[docs/dashboard-generation/engineering.md](../../../docs/dashboard-generation/engineering.md).

## Files

| File | Contents |
|---|---|
| `types.go` | the Grafana JSON types: `Dashboard`, `Panel`, `Target`, `Variable`, `Datasource` |
| `spec.go` | `Spec`, the input: a MIB module, panels, variables, title, description and tags |
| `template.go` | `Engine`, which renders and validates |
| `writer.go` | `Writer`, which writes, lists, loads and cleans dashboard files |

## Example

```go
module := &mib.ModuleInfo{Name: "IF-MIB", Description: "Interfaces"}

spec := template.NewDashboardSpec(module)
spec.AddPanel(template.Panel{
	ID:      1,
	Type:    "timeseries",
	Title:   "Inbound traffic",
	GridPos: &template.GridPos{H: 8, W: 12, X: 0, Y: 0},
	Targets: []template.Target{{
		Expr:  `rate(snmp_ifHCInOctets{device=~"$device"}[5m])`,
		RefID: "A",
	}},
})

w := template.NewWriter("grafana/provisioning/dashboards/_generated")
if err := w.WriteSpec(spec, "if-mib.json"); err != nil {
	return err
}
```

## Defaults

`Spec.ToGrafanaDashboard` sets:

| Field | Value |
|---|---|
| UID | the module name in lower case, with `_` and spaces changed to `-` |
| Title | the spec title, or `<module> - <description>` cut to 100 characters |
| Tags | the spec tags, or `snmp`, `mib` and the module name in lower case |
| Schema version | 39 |
| Refresh and time range | 30 s, last 6 hours, browser time zone |
| `device` variable | added when the spec has none: `label_values(snmp_up, device)`, with multi-select and All, on the datasource with UID `prometheus` |

## Validation

`Engine.Validate` checks a `Dashboard`; `Engine.ValidateJSON` checks its JSON
form. Among the rules:

- Panel IDs are at least 1 and unique, and each panel has a type.
- A grid position fits in Grafana's 24 columns.
- Variable names are unique.

## Writer

| Method | Does |
|---|---|
| `Write`, `WriteSpec` | writes one dashboard to the given file name |
| `WriteAll`, `WriteAllSpecs` | writes each dashboard to `<uid>.json`, or `<module>.json` for specs |
| `GenerateIndex`, `GenerateIndexFromSpecs` | writes `index.json`, a catalog of the dashboards |
| `ListDashboards` | returns the dashboard file names |
| `LoadDashboard`, `LoadIndex` | reads a file back |
| `Clean` | removes every `.json` file in the directory except `index.json` |

`WriteAll` and `Clean` take a directory. A non-empty one replaces the writer's
output directory for later calls too.

## Tests

`make test-grafana-template` runs the tests and
`make coverage-grafana-template` writes an HTML coverage report.
