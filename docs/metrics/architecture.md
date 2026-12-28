# Metrics architecture

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

How a poll becomes Prometheus series, and how a consumer learns what each
series means without parsing a MIB. Names, labels and the list of self metrics
are in [engineering.md](engineering.md).

## Data flow

```
poll results -> converter -> buffer ----------> queue -> one sender goroutine -> remote write
MIB store    -> index     -> catalog emitter -> queue
collector state -> /metrics endpoint, scraped by Prometheus
```

- The converter (`internal/metrics/table_index_cache.go:815`) names and labels
  every sample of a poll against one immutable MIB index.
- The exporter buffers samples and hands them to a queue. One goroutine writes
  the queue in order (`internal/metrics/sender.go:448`).
- The catalog emitter runs on its own timer
  (`internal/metrics/catalog_emitter.go:162`). It puts the catalog in the same
  queue and waits for the sender's answer.
- Metrics about the collector itself are scraped, not remote-written.

## Delivery

| Property | Value | Source |
|---|---|---|
| Hand-over to the queue | at `prometheus.batch_size` samples (default 1000), or every `prometheus.flush_interval` (default 10 s) | `internal/config/config.go:104` |
| Request bound | `batch_size` samples and 4 MiB encoded, before compression; a larger batch is split. A single larger sample is sent alone | `request_bounds.go:10` |
| Memory bound | 10 batches, at least 100000 samples | `prometheus.go:27` |
| Age horizon | 6 flush intervals, at least 1 minute | `sender.go:53` |
| Send timeout | 30 s per batch, and per catalog | `sender.go:49` |
| Retried | transport errors, 429 and 5xx | `sender.go:24` |
| Not retried | any other response; the unsent rest of the batch is dropped as `rejected` | `sender.go:24` |

Before a send, `partition` (`sender.go:349`) removes the samples the endpoint
would refuse: older than the newest accepted sample of their series, or a
different value at an instant already taken. They are dropped as `superseded`
and the rest of the batch is sent. Samples out of order inside the batch are
sorted, not dropped.

A catalog passes the same check against heads of its own, so its series do not
use up the bound telemetry is checked within. Its refused rows are left out and
counted in `gonetmon_export_out_of_order_total`, but not as `superseded`: that
counter holds telemetry only.

The check knows only what this process has sent. It starts empty at every
process start, and each set of heads is cleared when it reaches 50000 series
(`sender.go:346`). Until a series is sent again, a sample older than the
endpoint's head is not detected, and the endpoint can refuse its whole request.

### Export ordering

Prometheus loses samples that arrive out of order, in two ways:

| Fault | Answer | Loss |
|---|---|---|
| Samples of one series descend inside one request | 200 | all but the newest, with no error |
| A sample is older than its series' committed head | 400 `out of order sample` | every sample in the request |

In the first case the receiver compares each sample with the committed head,
which does not move until the request commits. Only
`prometheus_tsdb_out_of_order_samples_total` on the receiver records the loss.

The second behaviour depends on the Prometheus version. The integration stack pins
3.14.0. `refusalCommitsTheRest` in `test/integration/ordering_test.go` holds the
expected result per version, and an unlisted version fails the test.

The exporter avoids both. It sorts each batch by series and time before it splits
the batch into requests, and `partition` removes the samples the endpoint has
already moved past, so one stale sample does not cost the request. With one sender,
two requests are never in flight together.

The counters are in [engineering.md](engineering.md#ordering-counters).

### Writers

The sender goroutine is the only writer to the endpoint. `SendCatalog`
(`prometheus.go:829`) puts the catalog in the sender's queue and waits. It
returns nil only when the endpoint took every row.

- A catalog never shares a request with device samples.
- It is outside the queue's memory and age bounds. To bound it, the queue holds
  one catalog at a time; a second is refused with `CatalogBusyError`.
- A refused catalog is discarded, not retried, and drops no device sample. When
  a batch ahead of it is refused and queued again, the catalog is discarded with
  that batch's error.
- While a catalog is being sent, the device samples behind it wait, for at most
  the send timeout.
- A catalog is not counted in `gonetmon_exports_total`,
  `gonetmon_export_dropped_samples_total` or `gonetmon_export_buffered_samples`,
  and it does not change the result of `Flush` or `Close`.
  `gonetmon_catalog_emissions_total` records its outcome.

## The metric catalog

Remote write v1 does not deliver metric metadata, so descriptions, units and
enumerations travel as ordinary series with the constant value 1:

```
snmp_metric_catalog{
  metric="snmp_ifInOctets", module="IF-MIB", object="ifInOctets",
  oid="...", kind="counter", description="...",
  identity_info_metric="snmp_ifname_info", index_labels="ifindex"
} 1

snmp_metric_enum{metric="snmp_ifOperStatus", value="1", label="up"} 1
```

| Label | Meaning |
|---|---|
| `metric` | the published metric name; the primary key |
| `module`, `object`, `oid` | the MIB object; absent for derived families |
| `unit` | the declared UNITS; absent when the MIB declares none |
| `kind` | `counter`, `gauge`, `enum`, `string` or `unknown` |
| `description` | the full DESCRIPTION text |
| `identity_label` | a label on the series that names the row |
| `identity_info_metric` | an info metric to join for the row's name |
| `index_labels` | the row's index labels |

An empty label is omitted. Neither family has a `device` label, so the size of
the catalog does not depend on the number of devices.

### Rows

There is one row per published name, not per MIB object
(`internal/metrics/catalog.go:238`):

| Object | Published as |
|---|---|
| numeric column or scalar | `snmp_<Name>` |
| text object | `snmp_<name>_info` |
| status column with a numeric value | both |

The derived families, `snmp_system_info` and `snmp_entity_sensor_*`, have rows
too (`catalog.go:338`). When two objects claim one name, the first definition
wins and `gonetmon_catalog_name_collisions` counts the other.

### Kind

| Kind | Rule (`catalog.go:132`) |
|---|---|
| `unknown` | the type did not resolve, usually because an imported module is missing |
| `enum` | the object has enumeration values |
| `counter` | `Counter32`, `Counter64`, `Counter`, `TimeTicks` |
| `string` | text and address types |
| `gauge` | every other numeric type |

The `_info` family of an object always has the kind `string`, and no unit or
enumeration rows.

A renderer selects a chart by `kind`. `unit` is optional: a missing unit never
hides a panel.

### Identity

`identityInfoMetric` (`catalog.go:312`) selects the column that names a row.
It takes the table's status columns in sorted order, without the enumerated
ones, and picks the first name that ends in `Name`, then `Descr`, then
`Description`, then `Alias`. With no match the row has no identity, and a
renderer uses the index. Entity sensor families use `identity_label`, because
the name is on the series.

### Scope and emission

- The catalog describes every family the loaded MIBs can produce, not only those
  this collector published. One emitter can then describe the whole fleet.
- `prometheus.emit_metric_catalog` designates the emitter. An unset key means
  false (`internal/config/types.go:144`). `deploy/config.yaml` and
  `config.example.yaml` set it to true.
- Set it on exactly one collector. The rows carry no device label, so two
  emitters would write the same series.
- The emitter writes at start and then every 2 minutes
  (`catalog_emitter.go:40`), inside Prometheus's 5-minute lookback. The first
  failed request ends that emission. An emission that left out rows counts as
  failed, although the other rows were delivered.

The exporter also records which names reached Prometheus in the last 24 hours
(`internal/metrics/catalog_registry.go:10`). That set feeds the coverage gauges
only. It does not limit what the catalog describes.

### Reading the catalog

A consumer makes two reads per family and lets the second win
(`internal/webui/api/catalog.go`):

1. `last_over_time(snmp_metric_catalog[1h])`, so a missed emission is not
   visible.
2. `snmp_metric_catalog`, the rows still being written, laid over the first.

Catalog rows are keyed by `metric`. Enumeration rows are keyed by `metric` and
`value`.

A MIB reload that changes a label creates a new series. For the length of the
Prometheus lookback, both the old and the new row answer the second read. The
consumer then orders the rows on their full label set, so the result is stable
but can be the old row.

Do not compare rows with `timestamp()` over a range function: Prometheus stamps
that output with the evaluation time.

### Alerts

`deploy/rules/catalog.yml` holds `MetricCatalogWriteFailing`,
`MetricCatalogNotBeingPublished` and `MetricCatalogCoverageDropped`. The shipped
`deploy/prometheus.yml` has no Alertmanager target, so they notify nobody until
one is configured.

## Entity sensors

Sensor readings are scaled into base units and named after the unit. The rules are
in [engineering.md](engineering.md#entity-sensors).

There is no metadata cache. The type, scale, precision, status and name of a
reading all come from the poll that returned the reading (`observeEntitySensors`,
`internal/metrics/entity_sensor_poll.go:122`). The metadata in memory is therefore
bounded by what the device answered in that poll, and a reused `entPhysicalIndex`
never inherits the scale or name of an earlier sensor.

Metadata is keyed by module and index, so a reading never uses the other module's
scale. Names are keyed by index, because `ENTITY-MIB` has one table.

## What it does not do

- It has no authentication or TLS setting for the remote-write endpoint
  (`internal/config/types.go`).
- It does not persist samples. Samples not delivered when the process stops are
  lost.
- It does not elect a catalog emitter.
