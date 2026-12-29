# Metrics engineering

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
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
| `snmp_entity_sensor_*` | scaled sensor readings, see [entity sensors](#entity-sensors) |
| `snmp_metric_catalog`, `snmp_metric_enum` | the catalog, see [architecture.md](architecture.md#the-metric-catalog) |

### `internal/promname`

`internal/promname/promname.go` is the only place that derives these strings.
No consumer builds one by hand.

| Function | Returns |
|---|---|
| `MetricName("ifInOctets")` | `snmp_ifInOctets` |
| `InfoMetricName("ifDescr")` | `snmp_ifdescr_info` |
| `IndexLabel("ifIndex")` | `ifindex` |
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
does a metric name contain an OID. A text value that no loaded MIB describes is
published as an info metric with a raw-OID name, such as `snmp__1_3_6_1_4_1_9_9_999_1_0_info`,
and is not counted. It is not published when it belongs to a known table: one from
a loaded MIB, or one the collector learned from the OIDs it polled.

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

## Entity sensors

How physical sensor readings (optical power, temperature, voltage, current, fan
speed) become correct values. The code is `internal/metrics/entity_sensor.go` and
`entity_sensor_poll.go`.

### Modules to assign

| MIB | Table | Needed for |
|---|---|---|
| `CISCO-ENTITY-SENSOR-MIB` | `entSensorValueTable`, `.1.3.6.1.4.1.9.9.91.1.1.1.1` | Cisco devices |
| `ENTITY-SENSOR-MIB` | `entPhySensorTable`, `.1.3.6.1.2.1.99.1.1.1` | agents that implement RFC 3433 |
| `ENTITY-MIB` | `entPhysicalTable`, `.1.3.6.1.2.1.47.1.1.1.1` | the name of each sensor |

Assign these modules to the device. No sensor is collected without them.
Assigning both sensor modules is safe: a device answers `NoSuchObject` for the
table it does not implement.

### Decoding

A sensor reports an integer, a scale and a precision:

```
quantity = value * 10^(scale exponent) / 10^(fractional digits)
```

For example, `-7328` with scale `milli(8)` and precision 0 is -7.328. `-75` with
scale `units(9)` and precision 1 is -7.5.

#### Scale

The exponent is `3 * (scale - 9)` for scales 1 to 17, with one exception
(`Exponent`, `entity_sensor.go:240`):

| Module | Scale 14 | Scale 15 |
|---|---|---|
| `ENTITY-SENSOR-MIB` | 10^15 | 10^18 |
| `CISCO-ENTITY-SENSOR-MIB` | 10^18 | 10^15 |

The modules disagree on these two values. RFC 3433 erratum 2008 corrects the
names `peta` and `exa` in the standard module and keeps the exponents. Do not
merge the two tables: a merged table is wrong by a factor of 1000 for one of the
modules. `TestSensorScaleExponentDiffersOnlyAtFourteenAndFifteen` guards this.

#### Precision

| Precision | Effect (`FractionalDigits`, `entity_sensor.go:294`) |
|---|---|
| 1 to 9 | divide by 10^precision |
| 0 | none |
| -8 to -1 | none; the value states accuracy, not scale |

#### Refused values

A scale or precision outside its range is refused, for every type. The values
`1000000000` and `-1000000000` mean overflow and underflow and are refused, and a
value beyond them is malformed. For `other`, `unknown` and `specialEnum`, every
32-bit integer is an ordinary reading, and a value outside that range is malformed.

A reading that cannot be interpreted is dropped and counted, never published.

### Sensor metrics

The unit is in the metric name.

| Sensor type | Metric |
|---|---|
| `voltsAC(3)`, `voltsDC(4)` | `snmp_entity_sensor_volts` |
| `amperes(5)` | `snmp_entity_sensor_amperes` |
| `watts(6)` | `snmp_entity_sensor_watts` |
| `hertz(7)` | `snmp_entity_sensor_hertz` |
| `celsius(8)` | `snmp_entity_sensor_celsius` |
| `percentRH(9)` | `snmp_entity_sensor_percent` |
| `rpm(10)` | `snmp_entity_sensor_rpm` |
| `cmm(11)` | `snmp_entity_sensor_cubic_meters_per_minute` |
| `dBm(14)` | `snmp_entity_sensor_dbm` |
| `dB(15)` | `snmp_entity_sensor_db` |
| `other(1)`, `unknown(2)`, `truthvalue(12)`, `specialEnum(13)`, undeclared | `snmp_entity_sensor_value` |

The vendored MIBs do not declare `dBm(14)` and `dB(15)`. They are defined in Go,
so the vendored files stay unchanged.

| Label | Source |
|---|---|
| `device` | the device's name |
| `oid` | the instance OID of the value column |
| `entphysicalindex` | the sensor's `entPhysicalIndex` |
| `entphysicalname` | `entPhysicalName`, or `entPhysicalDescr` when it is empty; absent without `ENTITY-MIB` |
| `sensor_type` | the declared type name, or `unrecognized` |

Device tags are added and cannot replace these labels.

The raw value columns `entPhySensorValue` and `entSensorValue` are not exported,
because the number is wrong without its scale. The type, scale, precision and
status columns are exported as ordinary readings.

### Dropped readings

A reading is published only when its status is `ok(1)`. A missing status is
refused, because the column is mandatory in both MIBs.

When the walk of a metadata column fails, the readings of that poll are dropped
and counted. When the walk of `ENTITY-MIB` fails, they are published without a
name.

`gonetmon_entity_sensor_dropped_total{device,reason}` counts each drop. The
reasons are a closed set:

| Reason | Cause |
|---|---|
| `missing_metadata` | the reading's own module described nothing at this index |
| `missing_type`, `missing_scale`, `missing_precision`, `missing_status` | that column is absent |
| `missing_reading` | no integer in the value column; such a value is skipped first, so this reason is not expected |
| `invalid_scale`, `invalid_precision` | the value is out of range |
| `overflow`, `underflow` | the device reported the sentinel |
| `malformed_value` | the value is not a valid integer reading |
| `status_unavailable` | the agent cannot read the sensor now |
| `status_nonoperational` | the agent considers the sensor broken |
| `status_unknown` | any status the MIBs do not declare |

A value column that holds no integer, such as `NoSuchInstance`, is skipped and not
counted. `unknown` is the fallback for an error with no reason. `sensor_type` is also a
closed set. A device therefore cannot create series by answering new values.

`gonetmon_entity_sensor_samples_total` counts published readings and
`gonetmon_entity_sensor_unnamed_total` counts published readings without a name.

### Sensor queries

```promql
snmp_entity_sensor_dbm{device="core-01",entphysicalname=~".*Receive.*"}
snmp_entity_sensor_dbm - snmp_entity_sensor_dbm offset 7d
```

## Exporter

`PrometheusExporter` (`internal/metrics/prometheus.go`):

| Method | Contract |
|---|---|
| `Export` (:361) | buffers samples; does not wait for the endpoint |
| `Flush` (:398) | hands the buffer to the queue, waits for it to be sent, and returns the error |
| `SendCatalog` (:829) | queues the catalog for the sender and waits; nil only when the endpoint took every row |
| `Close` (:720) | drains for at most 15 s; returns `DroppedError` when samples were lost, a catalog not included |

Invariants:

- A delivered sample is never sent again. When a batch is partly delivered, only
  the remainder is retried (`keepWhatLanded`, `sender.go:493`).
- Every sample that is given up on is counted, with a reason.
- A catalog is never retried. What `SendCatalog` returns is the only report of
  its loss to the caller; see [writers](architecture.md#writers).
- One stale sample does not reject a batch, for series this process has already
  sent. See [export ordering](architecture.md#export-ordering).

Errors are typed: `ConfigError`, `ClosedError`, `MarshalError`, `RequestError`,
`SendError`, `RemoteWriteError`, `DroppedError`, `CatalogBusyError`.

### Configuration

| Key under `prometheus` | Default | Meaning |
|---|---|---|
| `remote_write_url` | none; required | the remote-write endpoint |
| `batch_size` | 1000 | samples per request, and the flush trigger |
| `flush_interval` | 10 | seconds between flushes |
| `emit_metric_catalog` | false | this collector writes the metric catalog |

`batch_size` and `flush_interval` must be positive
(`internal/config/types.go:249`).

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

`gonetmon_exports_total` counts attempts to send a batch, not requests or samples.
A batch that is retried counts as `error` at each failed attempt. A batch with
nothing left to send is not counted. The meaning of each metric in operation is
in [user.md](user.md).

#### Ordering counters

| Counter | Meaning |
|---|---|
| `gonetmon_export_repaired_order_total` | samples that arrived out of order and were sorted; nothing is lost. The usual cause is two overlapping polls of one device |
| `gonetmon_export_out_of_order_total` | samples the endpoint would refuse: behind the head, or a different value at the same instant. Catalog rows are included |
| `gonetmon_export_dropped_samples_total{reason="superseded"}` | those samples, dropped before the request. Catalog rows are not included |
| `gonetmon_export_dropped_samples_total{reason="rejected"}` | samples lost to a refusal the exporter did not predict |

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

Only the designated emitter updates `gonetmon_catalog_series`,
`gonetmon_catalog_undescribed_metrics`, `gonetmon_catalog_unknown_kind`,
`gonetmon_catalog_name_collisions` and the last success. On any other collector
they stay 0.

## Tests

| Target | Covers |
|---|---|
| `make test-metrics` | conversion, labels, sender, catalog, entity sensors |
| `make test-promname` | the name contract between exporter and consumers |
| `make integration-test-ordering` | the ordering rules against a real Prometheus |

`friendly_names_test.go` and `internal/poller/forget_test.go` cover the
retention of friendly names.

### Catalog delivery tests

These are in `internal/metrics/sender_test.go` and use a local endpoint.

| Test | Guards |
|---|---|
| `TestTheCatalogAndTelemetryNeverOverlapOnTheWire` | one writer to the endpoint |
| `TestARefusedCatalogCostsNoTelemetry` | a refusal drops no sample and changes no telemetry counter |
| `TestAStaleCatalogRowDoesNotCostTheCatalog` | only the rows the endpoint would refuse are left out |
| `TestACatalogOlderThanItsHeadIsRefusedWhole` | an emission older than the last one is never sent |
| `TestAnOutageReleasesTheCatalogWaiter`, `TestShutdownFinishesACatalogWithNoTelemetryQueued` | `SendCatalog` always gets an answer |

### Ordering tests

`make integration-test-ordering` runs against the Prometheus of the integration
stack and contacts no device. The tests build two polls with fixed timestamps and
export them in completion order, so each run has the same disorder.

| Test | Proves |
|---|---|
| `TestDisorderInsideOneRequestIsDiscardedWithoutASound` | disorder inside a request loses samples with a 200 |
| `TestOneReadingBehindTheHeadIsRefusedAtItsMeasuredCost` | the cost of a sample behind the head |
| `TestOverlappingPollsAreRepairedAndNothingIsLost` | the exporter delivers both of two overlapping polls |
| `TestAPollTheEndpointHasMovedPastIsDroppedNotRetriedForever` | a superseded poll is dropped, not retried |

### Entity sensor tests

| Test | Guards |
|---|---|
| `TestOpticalDOMMatchesMeasuredValues` | real device encodings decode to the right dBm |
| `TestEntitySensorDropReasonsStayBounded`, `TestEntitySensorTypeLabelsStayBounded` | the closed label sets |
| `TestEntitySensorMetadataNeverOutlivesItsPoll`, `TestEntitySensorNameNeverOutlivesItsPoll` | nothing is kept between polls |
