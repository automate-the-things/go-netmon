# Export ordering

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

What Prometheus does with samples out of order, and how the exporter avoids
both kinds of loss. The integration stack pins Prometheus 3.14.0, and the tests
below state its behaviour.

## What the receiver does

| Fault | Answer | Loss |
|---|---|---|
| Samples of one series descend inside one request | 200 | all but the newest, with no error |
| A sample is older than its series' committed head | 400 `out of order sample` | every sample in the request |

In the first case the receiver compares each sample with the committed head,
which does not move until the request commits. Only
`prometheus_tsdb_out_of_order_samples_total` on the receiver records the loss.

The second behaviour depends on the Prometheus version.
`refusalCommitsTheRest` in `test/integration/ordering_test.go` holds the
expected result per version, and an unlisted version fails the test.

## What the exporter does

- It sorts each batch by series and time before it splits the batch into
  requests.
- `partition` (`internal/metrics/sender.go:312`) removes the samples the
  endpoint has already moved past, so one stale sample does not cost the
  request.
- One sender goroutine sends all device samples, so two requests with device
  samples are never in flight together. The metric catalog is written by a
  second goroutine and shares no series with them; see
  [architecture.md](architecture.md#writers).

The exporter knows only the heads it wrote itself. After a restart, or after its
table of 50000 series is cleared, it cannot detect a stale sample until it has
sent that series again.

## Counters

| Counter | Meaning |
|---|---|
| `gonetmon_export_repaired_order_total` | samples that arrived out of order and were sorted; nothing is lost. The usual cause is two overlapping polls of one device |
| `gonetmon_export_out_of_order_total` | samples the endpoint would refuse: behind the head, or a different value at the same instant |
| `gonetmon_export_dropped_samples_total{reason="superseded"}` | those samples, dropped before the request |
| `gonetmon_export_dropped_samples_total{reason="rejected"}` | samples lost to a refusal the exporter did not predict |

Each publishes 0 from the first scrape.

## Tests

```
make integration-test-ordering
```

The tests run against the Prometheus of the integration stack and contact no
device. They build two polls with fixed timestamps and export them in completion
order, so each run has the same disorder.

| Test | Proves |
|---|---|
| `TestDisorderInsideOneRequestIsDiscardedWithoutASound` | disorder inside a request loses samples with a 200 |
| `TestOneReadingBehindTheHeadIsRefusedAtItsMeasuredCost` | the cost of a sample behind the head |
| `TestOverlappingPollsAreRepairedAndNothingIsLost` | the exporter delivers both of two overlapping polls |
| `TestAPollTheEndpointHasMovedPastIsDroppedNotRetriedForever` | a superseded poll is dropped, not retried |
