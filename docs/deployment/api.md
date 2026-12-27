# Deployment — API

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

Deployment adds no endpoints. This page says where the existing ones listen on
an appliance and which cross a host boundary. The features that own them
document the endpoints.

## 1. Listening sockets

| Port | Bound to | Process | Surface | Reaches beyond the host |
|---|---|---|---|---|
| 8080 | all interfaces | `go-netmon-webui` | Web UI and management API | **Yes** |
| 9080 | all interfaces | `go-netmon` | Poller control API | Yes, but nothing should |
| 9100 | all interfaces | `go-netmon` | The poller's own Prometheus metrics | Yes, but nothing should |
| 9090 | `127.0.0.1` only | `prometheus` | Query API, remote-write receiver, admin | **No** |

Only 8080 is meant to be reached from off the appliance. 9080 and 9100 bind
all interfaces because the code takes a plain `listen_address`, not because
anything outside should connect; a host firewall is the right place to say so.

Port 9100 is also the conventional `node_exporter` port. To move the poller's
metrics, change `metrics.listen_address` in `config.yaml` and the `go-netmon`
scrape target in `prometheus.yml` together.

## 2. Trust

**The management API on 8080 is unauthenticated.** The device routes, such as
`GET /api/devices`, do not return a device's SNMP community or SNMPv3
passphrases; a device record says only whether each one is set. Anyone who
reaches the port can use the whole API, so do not expose it to a network you do
not trust without adding authentication in front of it. See
[security posture](architecture.md#6-security-posture) for what a caller can
read and change.

**Prometheus on 9090 is unauthenticated too**, which is why it binds loopback.
`--web.enable-lifecycle` means `POST /-/reload` and `POST /-/quit` are live;
`--web.enable-remote-write-receiver` means anything that can reach the port can
inject samples. Do not bind Prometheus to a routable address without a proxy
that restricts both.

## 3. Internal calls the deployment wires up

These are the calls the unit files' flags and environment establish. All are
loopback; none crosses a host boundary.

| From | To | Purpose | Configured by |
|---|---|---|---|
| `go-netmon` | `127.0.0.1:9090/api/v1/write` | Ship samples | `prometheus.remote_write_url` in `config.yaml` |
| `go-netmon` | `127.0.0.1:8080` | Fetch the device list at startup | `WEBUI_URL` in `go-netmon.service` |
| `go-netmon-webui` | `127.0.0.1:9090` | PromQL for the dashboard | `-prometheus` in `go-netmon-webui.service` |
| `go-netmon-webui` | `127.0.0.1:9080` | Register and control devices | `-poller` in `go-netmon-webui.service` |
| `prometheus` | `127.0.0.1:9100` | Scrape the poller's own metrics | `prometheus.yml` |
| `prometheus` | `127.0.0.1:9090` | Self-monitoring | `prometheus.yml` |

Change an address on both sides together. The poller starts either way and
produces nothing if they differ.

## 4. Health and readiness

`deploy.sh` waits for the web UI and `migrate.sh` waits for Prometheus. The
other endpoints are for checks by hand:

| Endpoint | Meaning |
|---|---|
| `GET :8080/` | Web UI is serving. `deploy.sh` polls it until it returns 200. |
| `GET :9080/health` | Poller is up. Returns `{"status":"healthy","version":"…"}`. |
| `GET :9090/-/ready` | Prometheus can answer queries. Not ready during WAL replay, which can take minutes after a migration. `migrate.sh` polls it. |
| `GET :9090/-/healthy` | Prometheus process is alive, replay or not. |
| `GET :9100/metrics` | Poll counters and durations, in Prometheus text format. |

## 5. Useful queries after a migration

Run these on the appliance:

```sh
# Samples of one metric before the migration; set time to a moment you know
curl -s 'http://127.0.0.1:9090/api/v1/query?query=count(up)&time=2026-01-31T00:00:00Z' | jq .

# How many distinct devices are reporting
curl -sG --data-urlencode 'match[]={__name__=~".+"}' \
    http://127.0.0.1:9090/api/v1/label/device/values | jq '.data | length'

# Total series in the head block
curl -s http://127.0.0.1:9090/api/v1/status/tsdb | jq '.data.headStats'

# Devices the web UI knows about
curl -s http://127.0.0.1:8080/api/devices | jq '.devices | length'
```

## 6. Configuring bind and target addresses

Every bind and target address resolves with the precedence
**flag > environment > config file > default**. A flag counts only if it was
set on the command line. The environment variable is `NETMON_` plus the key
upper-cased, with `.` replaced by `_`.

| Key | Env | Flag | Default |
| --- | --- | --- | --- |
| `api.listen_address` | `NETMON_API_LISTEN_ADDRESS` | `go-netmon -api-listen` | `0.0.0.0:8080` |
| `metrics.listen_address` | `NETMON_METRICS_LISTEN_ADDRESS` | `go-netmon -metrics-listen` | `0.0.0.0:9100` |
| `webui.listen_address` | `NETMON_WEBUI_LISTEN_ADDRESS` | `webui -listen` | `:8080` |
| `webui.prometheus_url` | `NETMON_WEBUI_PROMETHEUS_URL` | `webui -prometheus` | `http://localhost:9091` |
| `webui.poller_url` | `NETMON_WEBUI_POLLER_URL` | `webui -poller` | `http://localhost:9080` |
| `dashboard.prometheus_url` | `NETMON_DASHBOARD_PROMETHEUS_URL` | `mib-importer dashboard … --prometheus-url` | `http://prometheus:9090` |
