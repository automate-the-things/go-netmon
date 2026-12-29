# System architecture

> **Status: REFERENCE** · Last verified: 2026-12-27
> How the go-netmon processes fit together. Ports and volumes are those of `docker-compose.yml`.

## Processes

```
 SNMP devices
      ^ SNMP v1, v2c, v3
      |
 +----+-----+  remote write   +------------+  PromQL   +---------+
 |  poller  +---------------->| Prometheus |<----------+ Grafana |
 +----+-----+                 +-----+------+           +---------+
      ^ devices, status             ^ PromQL
      v device list at start        |
 +----+-----+                       |
 |  web UI  +-----------------------+
 +----+-----+
      ^ HTTP, WebSocket
      |
 browser, netmon CLI
```

| Process | Binary | Role |
| --- | --- | --- |
| Poller | `cmd/go-netmon` | Polls devices, resolves MIBs, writes metrics, generates Grafana files |
| Web UI | `cmd/webui` | Holds devices, profiles and MIB records; serves the pages and the management API |
| Prometheus | external | Stores and queries every metric |
| Grafana | external, optional | Shows the generated dashboards |

The poller needs a remote-write URL to start. The web UI and the poller each run
without the other: polling continues while the web UI is down, and edits are kept
while the poller is down.

## Ports

| Service | Container | Host | Use |
| --- | --- | --- | --- |
| Poller | 9080 | 9080 | Control API |
| Poller | 9100 | 9100 | Its own metrics |
| Prometheus | 9090 | 9091 | Queries, remote write |
| Grafana | 3000 | 3000 | Dashboards |
| Web UI | 8080 | 8082 | Pages, management API, WebSocket |

The poller's ports come from `api.listen_address` and `metrics.listen_address`.
Compose and the image health check expect `:9080` and `:9100`.
`config.example.yaml` sets the API to `:8080`, so change it in your copy.

The control API and the web UI have no authentication. See
[security posture](../deployment/architecture.md#6-security-posture).

## Data flow

**Configuration.** The web UI stores a change, then pushes the device to the
poller. When `WEBUI_URL` is set, the poller also reads the whole device list from
the web UI at start, in addition to the list in its configuration file. If that
fails, it uses the file alone. See [configuration sync](../startup-sync/engineering.md).

**Polling.** A worker per device reads the objects its MIB modules and filters
select. Results get their labels and go to Prometheus in batches. See
[sample labels](../metrics/engineering.md) and
[export ordering](../metrics/architecture.md#export-ordering).

**Metric catalog.** One poller per fleet publishes what each metric means as
series in Prometheus. See [metric catalog](../metrics/architecture.md#the-metric-catalog).

**Reading.** The web UI builds dashboards from Prometheus and streams live values
to browsers. See [web UI](../web-ui/architecture.md) and
[dashboard generation](../dashboard-generation/architecture.md).

## Storage

| Store | Owner | Compose volume | Content |
| --- | --- | --- | --- |
| Poller MIB store | Poller | `go-netmon-data` | Parsed MIBs |
| Web UI MIB catalog | Web UI | `webui-data` | Parsed MIBs |
| Web UI records | Web UI | `webui-data` | Devices, profiles, assignments |
| Uploaded MIB files | Both | `go-netmon-data` | MIB sources |
| Metrics | Prometheus | `prometheus-data` | Time series, kept 15 days |
| Grafana state | Grafana | `grafana-data` | Settings, users |

The first three are Pebble stores, and one process may open each. The two MIB
stores are separate for that reason. Only the uploaded files are shared.

The MIB stores use these keys (`internal/mib/storage/storage.go`):

| Prefix | Content |
| --- | --- |
| `oid:` | Object metadata by OID |
| `mod:` | Module |
| `tbl:` | Table |
| `name:` | Name to OID |
| `midx:`, `midxdone:` | A module's objects, and whether that index is built |

The record keys are in [web UI engineering](../web-ui/engineering.md#persistence).

## Deployment

The same processes run under Docker Compose or as systemd services. See
[deployment](../deployment/architecture.md).
