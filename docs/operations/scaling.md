# Scaling

> **Status: REFERENCE** · Last verified: 2026-12-23
> How cost grows with the number of devices and open browsers, and what bounds it.

## Fleet overview

`GET /api/devices/status` answers for every configured device with one call to
the poller, whatever the size of the fleet. The poller answers from in-memory
worker state.

| Query parameter | Meaning |
|---|---|
| `limit`, `offset` | The page. Without `limit` the whole fleet is returned. |
| `search` | Text to match. |
| `state` | One device state. |

The body carries the page, `total` (devices matching the filters), `configured`
(the whole fleet) and `summary` (every device counted by state). The browser
asks the server to search, filter, sort and page, and holds only the rows it
shows. Each viewer sets their own refresh interval in Settings, from 1 to 60
seconds, 30 by default.

## Live metric streaming

The web UI server queries Prometheus once per round for each subscribed query
and pushes the results to browsers.

- **Only the selected device.** A page subscribes to the device on screen. The
  fleet overview uses no metric stream.
- **Only what changed.** A client receives numbers only when the labels or
  values differ from the last ones it received. The timestamp is not compared,
  because Prometheus stamps an instant query with its evaluation time.
- **Every round is announced.** Unchanged queries are named in one
  `metrics_unchanged` frame per client. The browser replays the reading it
  holds, so charts keep advancing.
- **Change detection is per client.** A new dashboard gets current values at
  once. A frame that cannot be delivered is retried in the next round.

### Limits

| Limit | Value | Effect |
|---|---|---|
| Round interval | 5 s; `webui.stream_interval` in seconds | How often subscribed queries are read. One setting for all browsers. |
| `MaxQueriesInFlight` | 32 | Prometheus requests open at once in a round. The rest wait. |
| `MaxSubscriptionsPerClient` | 2048 | Subscriptions one browser may hold. A refused one gets an error frame. |
| `SteadyRoundsBeforeBackoff` | 6 | Unchanged rounds after which a query is read every other round. It returns to every round when the value moves. |

A round never overlaps the previous one: a tick that arrives while a round runs
is skipped. Disconnecting a client visits only that client's subscriptions, and
leaving a device releases its subscriptions.

The round interval does not follow a device's poll interval, so Prometheus is
queried several times per sample.

## Dashboards in the browser

A chart is built when its card scrolls into view or its first sample arrives. A
refresh updates rows in place.

## Measuring

| Test or benchmark | File |
|---|---|
| `TestFleetStatusHoldsUpAcrossManySessions`, `BenchmarkFleetStatus` | `internal/webui/api/fleet_status_scale_test.go` |
| `BenchmarkFleetStatusPayload` | `internal/webui/api/fleet_page_test.go` |
| `BenchmarkClientDisconnect` | `internal/webui/websocket/hub_scale_test.go` |
| `TestAMovingValueIsNeverDelayed`, `TestASettledValueIsAskedAboutLessOften` | `internal/webui/websocket/delta_test.go` |
| Frames, chart advance, subscription release, refresh | `tests/e2e/tests/{delta-streaming,subscription-teardown,refresh-stability}.spec.ts` |
