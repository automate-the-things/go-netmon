# Metrics engineering

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

Names, labels, the exporter's contract, and every metric the collector exports
about itself. The design is in [architecture.md](architecture.md).

## Names

A sample is named after the MIB object it instantiates. The row it came from is
in the labels, never in the name.

```
snmp_ifNumber{device="core-01"}
snmp_ifInOctets{device="core-01",ifindex="10",ifname="GigabitEthernet0/0"}
```

| Thing | Rule | Example |
|---|---|---|
| Numeric metric | `snmp_` + object name, sanitized | `snmp_ifInOctets` |
| Info metric | `snmp_` + object name in lower case + `_info` | `snmp_ifdescr_info` |
| Index label | index column name in lower case | `cbgppeer2remoteaddr` |
| Entity sensor | `snmp_entity_sensor_` + unit | `snmp_entity_sensor_dbm` |
| Unresolved OID | `snmp_` + instance OID, sanitized | `snmp__1_3_6_1_4_1_9_9_999_1_1` |

Sanitizing replaces each character outside `[a-zA-Z0-9_:]` with `_`. Metric
names keep their case; index labels and info metric names do not.

An OID resolves to an object by the longest matching prefix
(`internal/metrics/name_index.go`). When two modules define one OID, the first
definition wins.

### Families written by remote write

| Family | Content |
|---|---|
| `snmp_<Name>` | numeric readings |
| `snmp_<name>_info` | text scalars and status columns; value 1, text in `value` |
| `snmp_system_info` | `sys_descr`, `sys_object_id`, `sys_contact`, `sys_name`, `sys_location` |
| `snmp_entity_sensor_*` | scaled sensor readings, see [entity-sensors.md](entity-sensors.md) |
| `snmp_metric_catalog`, `snmp_metric_enum` | the catalog, see [architecture.md](architecture.md#the-metric-catalog) |

### `internal/promname`

`internal/promname/promname.go` is the only place that derives these strings.
No consumer builds one by hand.

| Function | Returns |
|---|---|
| `MetricName("ifInOctets")` | `snmp_ifInOctets` |
| `InfoMetricName("ifDescr")` | `snmp_ifdescr_info` |
| `IndexLabel("ifIndex")` | `ifindex` |
| `RawOIDMetricName(oid)` | the unresolved-OID name |
| `EntitySensorMetricName` | the entity sensor name for a sensor type |
| `IsInfoMetric` | whether a name is an info metric |
| `IdentityLabel` | the reading's label that holds an info metric's value |

Its consumers are `internal/webui/api`, `internal/grafana/builder` and
`internal/cli`. `internal/promname/contract_test.go` runs the real exporter and
fails when a derived name differs from an exported one. Add a case there for
each new consumer.

### Objects with no MIB

A numeric reading that no loaded MIB describes keeps a raw-OID name, and
`gonetmon_metric_name_unresolved_samples_total{device}` counts it. Only then
does a metric name contain an OID. A text value in a table column that no loaded
MIB describes is not published.

## Labels

### Structural labels

| Label | Source | Present on |
|---|---|---|
| `device` | the device's name | every SNMP sample |
| `oid` | the instance OID | numeric readings and entity sensors |
| index labels | the row index, decoded by the table's `INDEX` clause | table readings and status-column info metrics |
| friendly-name labels | the row's status columns | numeric table readings |
| `value` | the text or status | info metrics, except `snmp_system_info` |
| `sys_*` | the system group | `snmp_system_info` |

Take an index label from the table's own `INDEX` clause. Two tables that
describe the same peer can use different index columns.

To resolve a numeric series to its object, match the longest prefix of its
`oid` label. Select a row with label matchers, not with a regular expression on
`__name__`:

```promql
snmp_cbgpPeer2FsmEstablishedTransitions{device="core-01",cbgppeer2remoteaddr="203.0.113.218"}
```

### Friendly-name labels

A status column is a text or enumerated column that describes a row, such as
`ifDescr` or `ifOperStatus`. Its label is the column name in lower case. Its
value is the text, formatted with the DISPLAY-HINT, or the enumeration label.
This applies to every table in the loaded MIBs.

```promql
snmp_ifInOctets{device="core-01",ifdescr=~"GigabitEthernet.*"}
```

`ConvertSNMPResultsWithTableIndexes` first caches the names in a poll, then
labels its readings. The cache is per device
(`internal/metrics/friendly_names.go`):

- A poll replaces the names of each table it walked. A removed row loses its
  name, and a reused index never keeps the old name.
- A table that the poll did not return keeps its names.
- `Poller.RemoveDevice` calls the exporter's `metrics.DeviceForgetter`, which
  removes the device's names.

Readers do not block. Polls of different devices do not contend.

### Device tags

A device's `tags` are added to every SNMP sample of that device, info metrics
included (`mergeExtraLabels`, `internal/metrics/sample_labels.go:41`). A join of
a reading with an info metric can therefore filter both sides on the same tag:

```promql
snmp_ifInOctets{environment="prod"}
  * on (device, ifindex) group_left(value) snmp_ifdescr_info
```

A structural label always wins. A tag with the same name is dropped, and
`gonetmon_sample_label_conflicts_total{device,label}` counts it. Rename the tag
to clear it.

A tag that matches a friendly-name label is dropped only on rows whose name is
cached. Do not use such a name for a tag.

A change to a device's tags starts new series for that device.

### Converters without a MIB

`ConvertSNMPResultsToSamples` and `ConvertSNMPResultsWithInterfaceNames` publish
numeric readings and `snmp_system_info` only. They do not use the friendly-name
cache.

## Exporter

`PrometheusExporter` (`internal/metrics/prometheus.go`):

| Method | Contract |
|---|---|
| `Export` (:354) | buffers samples; does not wait for the endpoint |
| `Flush` (:393) | hands the buffer to the queue |
| `SendCatalog` (:844) | writes catalog rows directly, outside the queue |
| `Close` (:719) | drains for a bounded time; returns `DroppedError` when samples were lost |

Invariants:

- A delivered sample is never sent again. When a batch is partly delivered, only
  the remainder is retried (`keepWhatLanded`, `sender.go:449`).
- Every sample that is given up on is counted, with a reason.
- One stale sample does not reject a batch, for series this process has already
  sent. See [export-ordering.md](export-ordering.md).

Errors are typed: `ConfigError`, `ClosedError`, `MarshalError`, `RequestError`,
`SendError`, `RemoteWriteError`, `DroppedError`.

### Configuration

| Key under `prometheus` | Default | Meaning |
|---|---|---|
| `remote_write_url` | none | the remote-write endpoint |
| `batch_size` | 1000 | series per request, and the flush trigger |
| `flush_interval` | 10 | seconds between flushes |
| `emit_metric_catalog` | false | this collector writes the metric catalog |

`batch_size` and `flush_interval` must be positive
(`internal/config/types.go:247`).

## Self metrics

This is every metric the collector registers. They are served on `/metrics` at
the metrics listen address, `0.0.0.0:9100` by default.

"From start" means that the series exists at the first scrape with the value 0,
so an alert on its increase can fire. The others appear with their first event.

### Polling

| Metric | Type | Labels | From start |
|---|---|---|---|
| `gonetmon_polls_total` | counter | `device`, `status` | no |
| `gonetmon_poll_duration_seconds` | histogram | `device` | no |
| `gonetmon_device_unreachable` | gauge | `device` | at registration of the device |
| `gonetmon_mib_module_load_failures_total` | counter | `device`, `module` | no |

`gonetmon_device_unreachable` is 1 while a device answers no SNMP. Its series is
deleted with the device.

### Export

| Metric | Type | Labels | From start |
|---|---|---|---|
| `gonetmon_exports_total` | counter | `status`: `success`, `error` | yes |
| `gonetmon_export_dropped_samples_total` | counter | `reason`: `aged`, `depth`, `rejected`, `superseded`, `shutdown` | yes |
| `gonetmon_export_repaired_order_total` | counter | | yes |
| `gonetmon_export_out_of_order_total` | counter | | yes |
| `gonetmon_export_last_success_timestamp_seconds` | gauge | | yes |
| `gonetmon_export_buffered_samples` | gauge | | yes |
| `gonetmon_export_consecutive_failures` | gauge | | yes |
| `gonetmon_export_stalled` | gauge | | yes |

`gonetmon_exports_total` counts batches, not requests or samples. A batch with
nothing left to send is not counted. The meaning of each metric in operation is
in [export-health.md](../operations/export-health.md).

### Conversion

| Metric | Type | Labels | From start |
|---|---|---|---|
| `gonetmon_metric_name_unresolved_samples_total` | counter | `device` | no |
| `gonetmon_sample_label_conflicts_total` | counter | `device`, `label` | no |
| `gonetmon_entity_sensor_samples_total` | counter | `device`, `sensor_type` | no |
| `gonetmon_entity_sensor_dropped_total` | counter | `device`, `reason` | no |
| `gonetmon_entity_sensor_unnamed_total` | counter | `device` | no |

### MIB index

| Metric | Type | Labels | From start |
|---|---|---|---|
| `gonetmon_mib_index_objects` | gauge | | yes |
| `gonetmon_mib_index_tables` | gauge | | yes |
| `gonetmon_mib_index_rebuilds_total` | counter | `outcome`: `success`, `error` | no |
| `gonetmon_mib_index_last_rebuild_timestamp_seconds` | gauge | | yes |

### Catalog

| Metric | Type | Labels | From start |
|---|---|---|---|
| `gonetmon_catalog_series` | gauge | | yes |
| `gonetmon_catalog_published_metrics` | gauge | | yes |
| `gonetmon_catalog_undescribed_metrics` | gauge | | yes |
| `gonetmon_catalog_unknown_kind` | gauge | | yes |
| `gonetmon_catalog_name_collisions` | gauge | | yes |
| `gonetmon_catalog_emissions_total` | counter | `outcome`: `success`, `error` | no |
| `gonetmon_catalog_last_success_timestamp_seconds` | gauge | | yes |

A `gonetmon_catalog_undescribed_metrics` above zero means that this collector
publishes a name no loaded MIB describes. A `gonetmon_catalog_unknown_kind`
above zero means that a module has an unresolved import.

## Tests

| Target | Covers |
|---|---|
| `make test-metrics` | conversion, labels, sender, catalog, entity sensors |
| `make test-promname` | the name contract between exporter and consumers |
| `make integration-test-ordering` | the ordering rules against a real Prometheus |

`friendly_names_test.go` and `internal/poller/forget_test.go` cover the
retention of friendly names.
