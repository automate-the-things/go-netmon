# Deployment — architecture

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

## 1. Scope

This feature installs go-netmon as native systemd services onto a host that has
SSH, sudo and systemd, and nothing else. The host needs no container runtime
and no Go toolchain.

The Docker Compose stack at the repository root is the other way to run
go-netmon. [README.md](../../README.md) covers it.

## 2. Three units

The appliance runs three services: `go-netmon` (the poller), `go-netmon-webui`
and `prometheus`.

A Prometheus remote-write endpoint is required. go-netmon does not start
without one: `Config.Validate` in
[`internal/config/types.go`](../../internal/config/types.go) rejects an empty
`prometheus.remote_write_url`.

## 3. What stores what

go-netmon stores no time series. The poller walks SNMP, turns the results into
samples and pushes them to Prometheus by remote write. Prometheus is the
database, and removing it deletes the monitoring history.

| State | Store | Path on the appliance |
|---|---|---|
| Monitoring history (all samples) | Prometheus TSDB | `/var/lib/prometheus` |
| Device registry (addresses, credentials, profiles) | Pebble | `/var/lib/go-netmon/webui/webui.db` |
| Parsed MIB catalog, web UI's copy | Pebble | `/var/lib/go-netmon/webui/mib.db` |
| MIB modules as uploaded | files | `/var/lib/go-netmon/poller/uploaded` |
| Parsed MIB catalog, poller's copy | Pebble | `/var/lib/go-netmon/poller/mib-storage` |
| Generated Grafana dashboards | files | `/var/lib/go-netmon/dashboards` |
| Deployment configuration | YAML | `/etc/go-netmon/` |

Devices added through the web UI are not in `config.yaml`. They live in the web
UI's store and the poller pulls them at startup. Migrating a deployment means
moving that store, not copying a configuration file.

## 4. Components and process boundaries

Three long-running processes, three units, one host.

```
   SNMP (UDP 161)                  ┌──────────────────────────┐
  ┌────────────────────────────────┤  go-netmon.service       │
  │                                │  poller                  │
  ▼                                │  :9080 control API       │
 devices                           │  :9100 own metrics       │
                                   └───────┬──────────┬───────┘
                                           │          │ remote write
                          device list      │          ▼
                          (HTTP, loopback) │   ┌──────────────────────┐
                                           │   │ prometheus.service   │
   operator ──── :8080 ──┐                 │   │ TSDB, :9090 loopback │
                         ▼                 │   └──────────┬───────────┘
              ┌──────────────────────┐     │              │ PromQL
              │ go-netmon-webui      │◀────┘              │
              │ .service             │◀───────────────────┘
              │ device registry      │
              └──────────────────────┘
```

- **The web UI owns the device registry.** The poller is a consumer of it.
  The web UI starts first, and the poller runs without it if it is down.
- **Prometheus binds loopback only.** Nothing outside the host has any reason
  to reach it, and it has no authentication.
- **Device metrics are never scraped.** They arrive by remote write. The only
  scrape targets are the poller's own metrics and Prometheus itself.

## 5. Rejected alternatives

**Docker Compose on the appliance.** Rejected: a container runtime adds a
supervisor, a network stack and something to patch, in exchange for isolation
between three processes that trust each other.

**No Prometheus.** Rejected: go-netmon has no sample store of its own.

**A Prometheus on another host.** Not the default, but supported:
`WITH_PROMETHEUS=` skips the local server. The appliance then depends on that
host.

**Grafana on the appliance.** Rejected: go-netmon serves its own web UI, and
`internal/grafana/builder` generates dashboard JSON to import into a Grafana
elsewhere.

**A distribution package.** Rejected: hosting a package repository costs more
than an idempotent install over SSH.

## 6. Trust boundaries

- **The web UI is unauthenticated.** Every endpoint is open to whoever reaches
  the port, and `GET /api/devices` returns each device's SNMP community string
  in clear text. The unit binds `:8080` on all interfaces because an operator
  has to reach it; put the appliance on a network where that is acceptable, or
  put it behind something that authenticates. See
  [../operations/security-posture.md](../operations/security-posture.md).
- **SNMP credentials are stored unencrypted** in the web UI's Pebble
  store. `/var/lib/go-netmon` is mode 0750, owned by the service account.
- **All three services run as unprivileged system accounts** with an empty
  capability bounding set: `go-netmon` for the poller and web UI, `prometheus`
  for the store. Reachability is an SNMP answer, so no `CAP_NET_RAW` is needed.
- **The deployment channel is SSH with sudo.** Whoever can deploy has root on the
  appliance.

## 7. What this feature does not do

- **No TLS.** Not between the poller and Prometheus (loopback), and not on the
  web UI. Terminate TLS in front of the appliance.
- **No clustering and no high availability.** One appliance, one TSDB.
- **No rollback.** `install.sh` replaces binaries and units in place and keeps
  no copy of the old ones. A failed deploy reports the failure and stops. To go
  back, deploy the earlier version.
- **No secret management.** The deployment payload holds no secrets. Device
  credentials arrive through the web UI or with a migrated backup.
- **No backup of a native install.** `netmon-backup` works on a Docker Compose
  stack only. Stop the services and copy `/var/lib/go-netmon`,
  `/var/lib/prometheus` and `/etc/go-netmon`.
- **No decommissioning.** A migration copies and leaves the source stack as it
  was.
