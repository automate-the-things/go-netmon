# Deployment — architecture

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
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

A Prometheus remote-write endpoint is required. The poller does not start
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
UI's store. The poller pulls them when it starts, and the web UI registers them
with the poller when it starts. Migrating a deployment means moving that store,
not copying a configuration file.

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

## 6. Security posture

What a go-netmon deployment defends against, and what it does not. This covers the
native install and the Compose stack.

### The API has no authentication

**Anyone who can reach the web UI can read the SNMP community and SNMPv3
passphrases of every device.** They can also add, change and delete devices and
import MIBs. The device routes accept credentials but do not return them. Some
routes still return SNMP credentials in clear text, among them those in
[snmp-credentials/architecture.md](../snmp-credentials/architecture.md#web-ui-api),
and the correction is tracked in
[#1](https://github.com/jeremyhahn/go-netmon/issues/1).

The poller's control API and metrics endpoint have no authentication either.
There is no authorization, no rate limit and no TLS on any port. The control API
accepts credentials but does not return them.

The network is the access control. Run go-netmon only on a trusted management
network.

| Service | Default address | Shipped `deploy/config.yaml` |
|---|---|---|
| Web UI | `:8080` | default |
| Poller control API | `0.0.0.0:8080` | `:9080` |
| Poller metrics | `0.0.0.0:9100` | `:9100` |

All of these listen on every interface. `docker-compose.yml` publishes the web UI
on port 8082, the control API on 9080, the poller's metrics on 9100, Prometheus on
9091 and Grafana on 3000. Prometheus has no authentication there, and Grafana has
the login `admin`/`admin` unless you change it. On a native install Prometheus
listens on loopback only.

### Recommended deployment

- **Do not publish the ports to the internet.** Every client that reaches a port
  has full control, including other containers and processes on the host.
- **Bind to a private address.** Set `listen_address`, or the flags `-listen`,
  `-api-listen` and `-metrics-listen`, to a management interface or to
  `127.0.0.1`. Use a firewall if you keep the shipped addresses.
- **Use an authenticating reverse proxy** for access from any other network. It
  terminates TLS and authenticates users, and only the proxy reaches the service
  ports. The API has no session, so go-netmon needs no change.
- **Protect the files.** `config.yaml`, the web UI database and every backup
  contain credentials in clear text.
- **Protect the deployment channel.** It is SSH with sudo, so whoever can deploy
  has root on the appliance.

### What is defended

- **SNMP credentials in the poller's memory.** They are sealed with go-enclave
  and opened only for the length of a request. The web UI, the CLI and the disk
  are not covered. The device routes of the API keep credentials out of their
  responses; some other routes do not. See
  [snmp-credentials/architecture.md](../snmp-credentials/architecture.md).
- **Filesystem containment in `netmon-backup`.** Each path is resolved against an
  open directory handle, so a path cannot leave the chosen directory.
  `TestNothingBypassesTheContainment` guards this. See
  [backup and restore](../backup-restore/architecture.md).
- **Unprivileged services.** On a native install all three services run as system
  accounts with an empty capability bounding set: `go-netmon` for the poller and
  web UI, `prometheus` for the store. Reachability is an SNMP answer, so no
  `CAP_NET_RAW` is needed. `/var/lib/go-netmon` is mode 0750, owned by the service
  account.
- **MIB uploads.** An uploaded file name cannot leave the upload directory or
  follow a symbolic link in it. `TestUploadCannotWriteThroughASymlink` guards
  this.
- **Compose project ownership.** The backup tool refuses a project with a
  container that its compose file did not create, and a volume without the
  project's label.
- **Dependencies.** `make security` runs `govulncheck` and a `trivy` filesystem
  scan. The `security` job in `.github/workflows/ci.yml` runs the same checks.

### Reporting

Report a vulnerability privately as described in
[SECURITY.md](../../SECURITY.md). Do not open a public issue for it.

## 7. What this feature does not do

- **No TLS.** Not between the poller and Prometheus (loopback), and not on the
  web UI. Terminate TLS in front of the appliance. Planned: each program serves
  TLS 1.3 itself ([SPEC](../SPEC.md), row `tls13-only`).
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
