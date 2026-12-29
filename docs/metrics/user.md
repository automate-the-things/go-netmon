# Reading the export counters

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

The collector writes samples to Prometheus by remote write. These metrics say
whether that works, and which fault it is when it does not. The full list of
self metrics is in [engineering.md](engineering.md#self-metrics).

## Is anything lost

```
gonetmon_export_dropped_samples_total{reason="..."}
```

A value above zero means that samples were read from a device and never
delivered. Each reason publishes 0 from the first scrape, so an alert on `rate()`
can fire on the first drop. An absent series means that the running build does
not have the counter.

| Reason | What happened | What to do |
|---|---|---|
| `superseded` | another sample already holds that point of the series, or a newer one was accepted; only this sample is dropped | One or two for each device edit is normal. For a steady rate, look for overlapping polls |
| `aged` | the sample waited longer than six flush intervals, or one minute if that is longer | Check `gonetmon_export_consecutive_failures` and the endpoint. If the endpoint is healthy, check for a step in the collector's clock |
| `depth` | the queue reached its limit with fresh samples | The endpoint is slower than collection |
| `rejected` | the endpoint refused a request with a status that is not retried | Read the status in the log line `Discarding samples the endpoint refused for good`. The endpoint's answer is not logged |
| `shutdown` | the process stopped with samples in the queue | Normal when the endpoint was down. The log has `DATA LOSS: samples never reached Prometheus`, with the number in `samples` |

### Batches and samples

`gonetmon_exports_total{status}` counts attempts to send a batch. One attempt can
take several requests, and a batch that is retried counts as `error` at each failed
attempt. A batch whose samples were all dropped before the send is not counted.
`gonetmon_export_dropped_samples_total` counts samples. Do not divide one by the
other.

## Is anything out of order

| Metric | Meaning |
|---|---|
| `gonetmon_export_repaired_order_total` | samples sorted before the send; nothing is lost. The usual cause is two overlapping polls of one device |
| `gonetmon_export_out_of_order_total` | samples the endpoint would refuse. Device samples are dropped as `superseded`; catalog rows are left out of the catalog and counted only here |

See [export ordering](architecture.md#export-ordering).

## Is delivery keeping up

| Metric | Meaning |
|---|---|
| `gonetmon_export_buffered_samples` | samples accepted and not yet delivered, including the batch being sent |
| `gonetmon_export_consecutive_failures` | failed flushes since the last success |
| `gonetmon_export_last_success_timestamp_seconds` | time of the last successful flush; 0 if there was none |
| `gonetmon_export_stalled` | 1 when no flush has succeeded for five flush intervals, or one minute if that is longer. Counted from the last successful flush, or from the first sample if there was none |

A persistent `buffered_samples` with a rising `consecutive_failures` means that
remote write fails. Collection still runs.

**`gonetmon_export_stalled` can be 1 with nothing wrong.** After the first
sample, it does not check whether samples are waiting. A collector whose polls
are further apart than the threshold reports 1 between polls. It stays 0 until
the first sample arrives, so it does not show a collector that polls nothing. If
no flush has ever succeeded, later samples do not restart the count. Before you act,
check that `buffered_samples` or `consecutive_failures` is above zero. The
shipped alarm `MetricsNotReachingPrometheus` uses this gauge.

## Checking a device edit

`scripts/measure-export-health.sh` compares the counters before and after a
device edit and marks each one MATCH or UNEXPECTED:

```
scripts/measure-export-health.sh baseline
EXPECT_SHA256=$(sha256sum bin/go-netmon | awk '{print $1}') \
  scripts/measure-export-health.sh edit
```

`edit` assigns a MIB to a device, switches the assignment six times, on and off
in turn, and deletes it. **Choose a MIB that the device does not have**: the last step
deletes the assignment, also one that was there before.

| Variable | Default |
|---|---|
| `METRICS_URL` | `http://127.0.0.1:9100/metrics` |
| `API_URL` | `http://127.0.0.1:8080` |
| `DEVICE_ID` | 3 |
| `MIB_ID` | 171 |
| `EXPECT_SHA256` | none; the build is then reported as not verified |
| `UNIT` | `go-netmon`, the systemd unit to check |
| `STATE_FILE` | `measure-export-health.state` in `$TMPDIR`, or in `/tmp` |

Set `DEVICE_ID` and `MIB_ID` to a device and a MIB of your installation.

The script compares `EXPECT_SHA256` with the image the service executes, not
with the file on disk, so it finds a service that was not restarted. It stops
when they differ or when it cannot read the running image. `edit` also stops
when an expected series is absent.

`make test-export-health` tests the script against captured output and contacts
no service.

### Expected result

A device edit replaces the device's poll worker. The results of a poll in flight
are discarded.

| Counter | Expected |
|---|---|
| `repaired_order_total` | may rise by a few |
| `superseded` | may rise by a few |
| `out_of_order_total` | flat, or equal to `superseded` when no catalog row was left out |
| `aged`, `depth`, `rejected` | no change |

For any other result, read the collector's log.
