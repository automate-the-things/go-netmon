# Web UI architecture

> **Status: NORMATIVE** · Scope: `cmd/webui`, `internal/webui` · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

## Problem

An operator needs one place to manage devices, profiles and MIBs, choose what
each device polls, and watch live readings. The poller must keep polling when
that place is down.

## Shape

The web UI is its own process, separate from the poller. It serves an embedded
single-page application, an HTTP API and one WebSocket endpoint. It keeps its
own records and reads all metrics from Prometheus.

| Component | Path | Role |
| --- | --- | --- |
| Entry point | `cmd/webui` | Flags, configuration, startup order, signals |
| Server | `internal/webui/api` | HTTP routes, dashboards, SNMP probes, timeout budget |
| Hub | `internal/webui/websocket` | Subscriptions, streaming rounds, frame protocol |
| Record store | `internal/webui/storage` | Devices, profiles, MIB records, assignments |
| Poller client | `internal/webui/client` | Pushes devices to the poller, reads their status |
| MIB provider | `internal/webui/provider` | Serves parsed MIB definitions |
| Alarms | `internal/webui/alarm` | Evaluates the configured alarm rules |
| Browser code | `internal/webui/static` | HTML, CSS and plain JavaScript, no build step |

## Rejected alternatives

| Alternative | Why not |
| --- | --- |
| One MIB catalog shared by both processes | Pebble admits one process per directory. Each process keeps its own catalog, and only the uploaded MIB files are shared. |
| Let the browser compute which objects are polled | The verdict depends on filters and on the poller's table and access rules. The server runs the poller's own selection code. |

## Data flow

1. **Configuration.** The browser writes a device, profile or assignment to the
   HTTP API. The server stores it, then pushes the device to the poller with its
   modules and per-module filters. The modules are the union of the device's
   direct assignments and those of its profiles.
2. **Poller startup.** With `WEBUI_URL` set, the poller fetches its device list
   from the web UI once at start. See [configuration sync](../startup-sync/engineering.md).
3. **Web UI startup.** The web UI registers every enabled device with the poller.
4. **Dashboards.** The server builds panels and their queries from the metric
   catalog in Prometheus. See
   [dashboard generation](../dashboard-generation/architecture.md).
5. **Live readings.** The browser subscribes to queries. The hub runs each
   distinct query once per round and sends the result to every subscriber.
6. **History.** The browser reads time ranges over the HTTP API.

## Failure behaviour

| Operation | Poller unreachable |
| --- | --- |
| Create or update a device | The record is saved. The push failure is logged. |
| Change an assignment or profile | The record is saved. The push failure is logged. |
| Delete a device | `503`, and nothing is deleted. |
| Fleet status | Every enabled device is listed as `unknown` with the reason, and a disabled one as `disabled`. |

A delete detaches the device from the poller first
(`internal/webui/api/device.go`). A record deleted while its polling continues
would leave SNMP traffic with nothing in the UI to stop it. A poller that does
not hold the device satisfies the detach, so a failed delete can be retried.

A device pushed without its own poll interval carries `poll_interval: 0`. The
poller reads that as its global default, so a later change of the default still
reaches the device.

A disabled device is not registered with the poller, and disabling a registered
device removes it. The poller's control API starts a worker for every device it
is given.

## Trust boundaries

- There is no authentication or authorization. Whoever reaches the port has full
  control. See [security posture](../deployment/architecture.md#6-security-posture).
- Device responses state which credentials are set, never their values. Exports
  and some other routes carry SNMP credentials in clear text. See
  [SNMP credentials](../snmp-credentials/architecture.md#web-ui-api).
- The WebSocket upgrader accepts any origin
  (`internal/webui/api/websocket.go:18`).
- The browser loads the chart library from a public CDN.
- An uploaded file name is reduced to its base name before use.

## What it does not do

- It does not store metrics. Without Prometheus there are no dashboards, live
  readings or alarms.
- It does not poll on a schedule. It sends SNMP only for a connection test or a
  walk that a user asks for.
- It does not provide accounts, rate limits or an audit log.
- FIPS builds have no live stream. See [the WebSocket protocol](api.md).
