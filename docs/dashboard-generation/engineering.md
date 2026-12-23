# Dashboard generation engineering

> **Status: NORMATIVE** · Scope: `internal/webui/api`, `internal/grafana`, `cmd/mib-importer` · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

## Web UI dashboard

The endpoints are in the [HTTP API reference](../api/api.md). The code is
`dashboard_gen.go`, `dashboard_tables.go`, `catalog.go` and `catalog_cache.go`
in `internal/webui/api`.

### Response

| Field | Content |
| --- | --- |
| `device`, `title` | What the dashboard shows |
| `mib` | The module, when there is only one |
| `panels` | One per metric, sorted by title without regard to case |
| `tables` | Panels grouped by module and index labels |
| `mibs` | Per module: whether it reports, its chart count, undescribed metrics, a note |
| `warnings` | Text for the reader |
| `catalog_unavailable` | True when the catalog could not be read |

A panel carries `id`, `title`, `type`, `metric`, `query` and what the catalog
says about the metric: module, object, OID, kind, unit, description, enum values
and the labels that name and index its series.

### Panel rules

| `type` | Used for | Query |
| --- | --- | --- |
| `rate` | Counters | `rate(<metric>{device="…"}[<window>])` |
| `line` | Numeric readings | The metric |
| `state` | Enumerations | The metric |
| `text` | Values carried in a label | The metric |

- The type comes from the declared kind, never from the metric's name.
- The rate window is 8 poll intervals, and at least one minute.
- A text twin of a metric is dropped when the numeric metric is present.

### Tables

- A panel with index labels belongs to one table. It stays in `panels` too.
- A column whose value is the same in every row is marked, so a reader can see
  it once in a summary instead of in each row.
- Columns that vary are shown by default: states and text, and up to 4 numeric
  columns.

### Catalog cache

- The catalog is read again every 5 minutes and after a MIB import.
- A read that fails keeps the catalog already held.
- An empty catalog is not an error. It means no poller publishes one. See
  [metric catalog](../metrics/architecture.md).

## Grafana files

`internal/grafana/builder` makes the panels, queries and variables.
`internal/grafana/template` holds the dashboard types and writes the files.

### Scalars

| Object | Panel | Query |
| --- | --- | --- |
| Counter | Time series | `rate(snmp_<Object>{device=~"$device"}[5m])` |
| Gauge | Stat | `snmp_<Object>{device=~"$device"}`, instant |
| Gauge whose unit or name has `percent`, `utilization` or `usage` | Gauge, 0 to 100, thresholds at 80 and 90 | As above |
| String | Table | As above. It returns no data, because the poller publishes text as `snmp_<object>_info` |
| Other | Stat | As for a gauge |

A counter whose name has `octet`, `byte`, `hcin` or `hcout` is multiplied by 8,
to give bits per second.

### Table columns

| Column | Panel |
| --- | --- |
| Counter, by type or by a name with `octet`, `pkt`, `packet`, `error`, `discard`, `drop`, `collision` or `frame` | Time series of the rate |
| Gauge | Time series |
| Other | One full-width `<table> - Details` panel for the table |

- Every column query adds `ifname=~"$interface"`. A table without that label
  shows data only while the variable is **All**.
- The legend is `{{device}} - {{ifname}} [{{ifindex}}]`.
- A column whose table is unknown is left out.

### Dashboard

- The UID is the module name in lower case, with `_` and spaces as `-`.
- The title is the module and its description, cut to 100 characters.
- The tags are `snmp`, `mib` and the module.
- `device` and `interface` are variables that take several values or **All**.
  `interface` exists only when the module has table columns.
- Panels are 12 wide and 8 high, scalars first. The order of tables is not fixed.
- The range is the last 6 hours, refreshed every 30 seconds.
- Units come from the object's UNITS clause, and otherwise from its name.

### Prometheus filter

With a Prometheus URL, only objects that have a series get a panel, and a module
with none gives no dashboard. If Prometheus does not answer, the generator warns
and uses every pollable object. The poller's endpoint does not filter.

### Poller endpoint

`POST /api/dashboards/generate` on the poller generates every module and
overwrites what is there. It writes to `DASHBOARD_PATH`, by default
`/app/dashboards`. See the [HTTP API reference](../api/api.md).

### Provisioning

`grafana/provisioning/dashboards/dashboard.yml` defines two file providers,
scanned every 10 seconds:

| Provider | Grafana folder | Directory |
| --- | --- | --- |
| SNMP MIB Dashboards | SNMP | `_generated` |
| Manual Dashboards | top level | `manual` |

Compose mounts `_generated` into the poller at `/app/dashboards`. The panels use
the `Prometheus` data source that the repository provisions.

Metric names follow [metric naming](../metrics/engineering.md).

## Tests

| Target | Covers |
| --- | --- |
| `make test-webui-api` | Panels, tables, coverage and the catalog cache |
| `make test-grafana` | Builder and file writer |
| `make test-mib-importer` | The `dashboard` command |
