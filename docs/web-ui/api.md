# Web UI WebSocket protocol

> **Status: NORMATIVE** · Scope: `GET /ws` · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

This page covers the live metric stream. The HTTP endpoints are in the
[HTTP API reference](../api/api.md).

## Connection

`GET /ws` upgrades to a WebSocket. Every message is one JSON object with a
`type`. There is no authentication, and any origin is accepted.

A FIPS build cannot perform the handshake, which needs SHA-1. There `/ws`
answers `501` with a JSON body holding `error`, `reason` and `alternative`
(`internal/webui/api/websocket_fips.go`).

The server pings every 54 seconds and closes a connection that is silent for 60
seconds. A write may take 10 seconds.

## Client frames

| `type` | Fields | Effect |
| --- | --- | --- |
| `subscribe` | `queries`, optional `supports` | Adds PromQL queries to this client's subscriptions |
| `unsubscribe` | `queries` | Removes them |
| `resync` | `queries` | Sends a whole reading of each named query in the next round that reads it. A query on the slower rate may take one round more |

```json
{ "type": "subscribe", "queries": ["snmp_ifOperStatus{device=\"router-01\"}"], "supports": ["all_steady"] }
```

- `supports` names optional frame shapes the client can apply. `all_steady` is
  the only one. A client that names none receives none.
- `resync` must name its queries. One without `queries` does nothing.
- A malformed message is logged and ignored.
- Subscribing does not send a reading at once. The next round does.

## Server frames

| `type` | Fields | Meaning |
| --- | --- | --- |
| `metric_snapshot` | `query`, `seq`, `metrics`, `timestamp` | The whole reading of one query |
| `metric_delta` | `query`, `seq`, `base_seq`, `delta`, `timestamp` | The change since `base_seq` |
| `metrics_unchanged` | `queries`, or `all_steady: true` | These queries, or all of the client's, have no new reading. A query on the slower rate is named here even in a round that did not read it |
| `error` | `error` | Subscriptions were refused |

```json
{
  "type": "metric_snapshot",
  "query": "snmp_ifOperStatus{device=\"router-01\"}",
  "seq": 1,
  "metrics": [
    { "metric": { "device": "router-01", "ifindex": "1" }, "value": 1, "timestamp": 1700000000 }
  ],
  "timestamp": 1700000000
}
```

```json
{
  "type": "metric_delta",
  "query": "snmp_ifOperStatus{device=\"router-01\"}",
  "seq": 2,
  "base_seq": 1,
  "delta": {
    "changed": [
      { "metric": { "device": "router-01", "ifindex": "1" }, "value": 2, "timestamp": 1700000005 }
    ],
    "removed": [ { "device": "router-01", "ifindex": "7" } ]
  },
  "timestamp": 1700000005
}
```

- `changed` holds new and changed series. `removed` holds the full label set of
  each series that is gone. Either is omitted when empty.
- `NaN` and infinite readings are dropped.

## Sequence rules

- `seq` belongs to one query. It starts at 1 and rises only when a value or the
  set of series changes. A new timestamp alone is not a change.
- A client applies a delta only when it holds `base_seq`. Otherwise it discards
  the delta and sends `resync`.
- The server sends a delta only to a client it knows to be at `base_seq`, and a
  snapshot to any other.
- Every 20th change is sent as a snapshot.
- A query with no subscribers is forgotten, along with its sequence.

## Rounds

- The hub re-reads every subscribed query once per stream interval: 5 seconds,
  or `webui.stream_interval`.
- One query runs once per round, however many clients subscribe to it.
- Rounds do not overlap. If a round overruns, one tick is held and the next round
  starts at once. Further ticks are dropped.
- A query unchanged for 6 rounds is read every other round until it changes or
  gains a subscriber.
- A failed Prometheus query is logged by the server. The client is not told.

## Limits

| Limit | Value | On reaching it |
| --- | --- | --- |
| Subscriptions per client | 2048 | An `error` frame gives the number refused. The rest are kept. |
| Prometheus queries in flight | 32 | Further queries wait. |
| Frames queued per client | 256 | The frame is dropped. The client gets a snapshot in the next round that reads the query. |
