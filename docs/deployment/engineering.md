# Deployment — engineering contract

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-24
> Conflicts with this document are defects. Fix them here first.

## 1. Artifacts

| Path | What it is |
|---|---|
| `scripts/deploy.sh` | Build here, ship over SSH, install there. The `make deploy` entry point. |
| `scripts/migrate.sh` | Restore a containerised deployment's backup onto the appliance. |
| `deploy/install.sh` | Runs **on the target**, with sudo, from inside the shipped payload. |
| `deploy/go-netmon.service` | Poller unit. |
| `deploy/go-netmon-webui.service` | Web UI unit. |
| `deploy/prometheus.service` | Metrics backend unit. |
| `deploy/config.yaml` | Seed configuration, native paths. |
| `deploy/prometheus.yml` | Seed scrape configuration. |
| `deploy/rules/` | Prometheus alert rules, installed to `/etc/go-netmon/rules`. |

`deploy.sh` copies a payload to the target, and `install.sh` installs from it:

| Payload | Installed |
|---|---|
| `bin/` | Always: `go-netmon`, `go-netmon-webui`, `netmon`, `netmon-backup` and `mib-importer`, static linux/amd64 builds. `prometheus` only with `--with-prometheus`. |
| `mibs/standard/` | Always, so a new install can parse the standard modules. |
| `config.yaml` | When the target has none, or with `--force-config`. |
| `go-netmon.service`, `go-netmon-webui.service` | When they differ from the installed units. |
| `prometheus.service`, `prometheus.yml`, `rules/` | Only with `--with-prometheus`. The unit and `prometheus.yml` follow the rules above; the rule files are replaced each time. |

The web pages are built into `go-netmon-webui`, so the payload has no files for
them.

## 2. Invariants

The scripts hold these properties. A change that breaks one is a defect.

1. **Idempotent.** A second run changes nothing beyond replacing the binaries,
   the bundled standard MIBs and the alert rules and restarting the services.
   Units are compared before they are written.
2. **Operator data is never overwritten.** `/etc/go-netmon/config.yaml`,
   `/etc/go-netmon/prometheus.yml` and everything under `/var/lib` survive a
   redeploy. `FORCE_CONFIG=1` replaces the two configuration files and keeps
   each old one as `<file>.replaced-<timestamp>`. `/etc/go-netmon/rules` is not
   operator data: a deploy with Prometheus overwrites the shipped rule files.
   Other files in the directory stay.
3. **The migration source is read-only.** `migrate.sh` never contacts the
   source host. It consumes a backup directory and nothing else.
4. **Checksums are verified before anything is stopped**, and again after
   upload.
5. **Restores are atomic per component.** Extraction goes to `<dest>.incoming`
   and is renamed into place; the previous directory is kept as
   `<dest>.replaced`. A failed extraction leaves the old data in place.
6. **Services are restarted on every exit path** of the migration, including
   interruption, via a shell `trap`.
7. **The target needs no toolchain.** Binaries are built on the deploy host
   with `CGO_ENABLED=0`, so they do not depend on the appliance's libc.

## 3. Paths and accounts

Created by `deploy/install.sh`. An environment variable overrides each one when
you run `install.sh` directly. `deploy.sh` does not pass them on, and the unit
files name the default paths and accounts, so change the units to match:

| Variable | Default | Owner | Mode |
|---|---|---|---|
| `BIN_DIR` | `/usr/local/bin` | `root:root` | 0755 |
| `CONF_DIR` | `/etc/go-netmon` | `root:root` | 0755 |
| `DATA_DIR` | `/var/lib/go-netmon` | `go-netmon:go-netmon` | 0750 |
| `PROM_DATA_DIR` | `/var/lib/prometheus` | `prometheus:prometheus` | 0750 |
| `SHARE_DIR` | `/usr/local/share/go-netmon` | `root:root` | 0755 |
| `UNIT_DIR` | `/etc/systemd/system` | `root:root` | 0644 |

`go-netmon` and `prometheus` are system accounts created with
`--system --no-create-home --shell /usr/sbin/nologin`. `SVC_USER` and `PROM_USER`
override the names.

`config.yaml` and `prometheus.yml` are mode 0640, owned by root and readable by
the service's group. The data directory is 0750 because the web UI's store
holds SNMP credentials in clear text.

## 4. Paths set by the unit files

Two paths default to container mount points. `go-netmon.service` sets both:

| Env | Default (container) | Native |
|---|---|---|
| `MIB_UPLOADED_PATH` | `/app/data/uploaded` | `/var/lib/go-netmon/poller/uploaded` |
| `DASHBOARD_PATH` | `/app/dashboards` | `/var/lib/go-netmon/dashboards` |

## 5. The single-writer rule

Pebble admits one writer per directory. Three stores, three owners:

- `poller/mib-storage` — the **poller** writes it. The web UI gets the
  `poller` directory from `-mib-storage`. It reads MIB files there and writes
  uploads to `poller/uploaded`, and never opens the poller's store.
- `webui/mib.db` — the **web UI's** own catalog, set by `-mib-catalog`. It is
  separate so that the poller's store has one writer.
- `webui/webui.db` — the **web UI's** device registry, set by `-db`.

Never point two processes at one Pebble directory.

## 6. Startup ordering

The web UI must be serving before the poller starts.

- The poller fetches its device list from the web UI at startup. It tries five
  times over about 30 seconds, then logs
  `Continuing with local configuration...` and carries on.
- The seeded local configuration lists no devices, so a poller that starts too
  early runs and monitors nothing. The journal then has the
  `Continuing with local configuration...` line and no
  `Successfully synchronized N devices from WebUI`.
- `Poller started successfully with 0 enabled devices` is normal. It counts the
  devices in `config.yaml` only.
- The web UI loads its MIB catalog before it listens, which can take minutes.

The units enforce the order. `go-netmon-webui.service` is `Type=notify` with
`TimeoutStartSec=900`: it reports active only once its listener is bound
(`internal/sdnotify`). `go-netmon.service` has `After=` and `Wants=` on it, so
systemd starts the poller after that. `Wants=`, not `Requires=`, lets the
poller run when the web UI fails.

`go-netmon` and `prometheus` are `Type=simple`: systemd reports them active when
the process starts, not when it serves. Use the endpoints in
[api.md](api.md#4-health-and-readiness) to check those two.

## 7. Resource limits

The units are sized for a host with 4 GB of memory and 4 cores.

| Unit | `MemoryMax` | `MemoryHigh` | What uses the memory |
|---|---|---|---|
| `prometheus` | 1536M | 1280M | The head block, which grows with active series. |
| `go-netmon` | 768M | 640M | MIB parsing and polling. |
| `go-netmon-webui` | 512M | 448M | The MIB catalog, loaded at startup. |

The two go-netmon units set `LimitMEMLOCK=16M` for SNMP credentials; see
[user.md](user.md#locked-memory). They also set `MemoryDenyWriteExecute`, which
`prometheus.service` does not.

## 8. Retention

`prometheus.service` sets `--storage.tsdb.retention.time=90d`. Older history is
deleted for good, so raise the value before the data is needed.

## 9. Failure modes

| Symptom | Cause | Where to look |
|---|---|---|
| Poller exits immediately, `prometheus.remote_write_url cannot be empty` | No metrics backend configured | `/etc/go-netmon/config.yaml` |
| Poller runs, no device metrics appear | Web UI down, so the device list is empty | `journalctl -u go-netmon-webui` |
| Prometheus takes minutes to become ready after a migration | WAL replay over a restored TSDB | `curl 127.0.0.1:9090/-/ready` |
| `ProtectSystem=strict` denials on a new path | Path not in `ReadWritePaths` | `journalctl -u <unit>` |
| Unit killed with `MemoryMax` in the log | Ceiling hit | Raise the ceiling, or find the leak |

## 10. Tests

No automated test covers the deploy path; it needs a target host. The scripts
check themselves:

- **Lint**: `make lint-scripts` runs shellcheck.
- **Build**: `deploy.sh` stops on a build error before it contacts the target.
- **Preflight**: SSH, passwordless sudo, target architecture and systemd are
  checked before anything is copied.
- **After a deploy**: `deploy.sh` waits for every unit to be active and for
  `http://127.0.0.1:8080/` to answer 200, for up to `WEBUI_READY_TIMEOUT`
  seconds. On failure it prints the last 30 journal lines of each failed unit.
- **After a migration**: `migrate.sh` polls Prometheus on `/-/ready`, then
  reports the unit states.

To confirm a deployment, compare the device count and the metric history with
the source; see [user.md](user.md#5-confirming-a-deployment).
