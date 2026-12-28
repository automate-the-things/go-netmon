# Deployment — CLI

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

`HOST` is the appliance's hostname or address. `USER` is an SSH account on it
that can `sudo` without a password prompt. The appliance is x86-64.

## 1. `make` targets

| Target | What it does |
|---|---|
| `make deploy HOST=… [USER=…]` | Build, ship, install, enable, start and check. |
| `make deploy-dry-run HOST=…` | Print the plan; change nothing. |
| `make prometheus-bin` | Extract the Prometheus binary into `dist/`. |
| `make migrate HOST=… FROM=…` | Restore a backup onto the appliance. |
| `make migrate-dry-run HOST=… FROM=…` | Print the migration plan. |

Make-level variables:

| Variable | Default | Meaning |
|---|---|---|
| `HOST` | *(required)* | Target appliance. |
| `USER` | your login name | SSH user on the target. |
| `FROM` | *(required for migrate)* | Backup directory to restore. |
| `WITH_PROMETHEUS` | `1` | Install the metrics backend. Set empty to skip. |
| `PROMETHEUS_IMAGE` | `prom/prometheus:latest` | Image `prometheus-bin` extracts from. |
| `DEPLOY_ARGS` | — | Extra flags passed through to `deploy.sh`. |
| `MIGRATE_ARGS` | — | Extra flags passed through to `migrate.sh`. |

## 2. `scripts/deploy.sh`

```
deploy.sh --host HOST [options]
```

| Flag | Type | Env | Default | Meaning |
|---|---|---|---|---|
| `--host HOST` | string | `HOST` | *(required)* | Target hostname or address. |
| `--user USER` | string | `USER` | your login name | SSH user on the target. |
| `--with-prometheus` | bool | `WITH_PROMETHEUS` | off | Also install Prometheus. |
| `--prometheus-bin PATH` | string | `PROMETHEUS_BIN` | `dist/prometheus` | Binary to ship. Implies `--with-prometheus`. |
| `--skip-build` | bool | `SKIP_BUILD` | off | Use the binaries already in `bin/`. |
| `--force-config` | bool | `FORCE_CONFIG` | off | Replace `config.yaml` on the target, and `prometheus.yml` when Prometheus is deployed. |
| `--no-start` | bool | `NO_START` | off | Install and enable the units, start nothing and skip the final check. Services that already run are not stopped, see below. |
| `--dry-run` | bool | `DRY_RUN` | off | Print the plan; change nothing. |
| `-h`, `--help` | bool | — | off | Print the usage and exit 0. |
| — | string | `SSH_OPTS` | empty | Extra arguments for `ssh`. |
| — | int | `WEBUI_READY_TIMEOUT` | `900` | Seconds to wait for the web UI to answer 200. |

| Exit | Meaning |
|---|---|
| 0 | Every unit is active and the web UI answers 200. With `--dry-run` or `--no-start`: the steps finished, and the services were not checked. |
| 1 | A step failed. The last 30 journal lines of each failed unit go to stderr. |
| 2 | Usage error. |

`--no-start` does not stop services that are already running. They run the old
binaries until they are restarted. The units are enabled, so they also start at
the next boot.

A dry run contacts no host. With `--with-prometheus` it still needs the
Prometheus binary, so run `make prometheus-bin` first.

```sh
# First deployment of a self-contained appliance
make prometheus-bin
make deploy HOST=monitor.example.com USER=ops

# Redeploy new binaries, leaving configuration alone
make deploy HOST=monitor.example.com USER=ops

# Install and enable the units, but start nothing
./scripts/deploy.sh --host monitor.example.com --user ops --with-prometheus --no-start

# Deploy against a Prometheus that lives elsewhere
make deploy HOST=monitor.example.com USER=ops WITH_PROMETHEUS=
```

## 3. `scripts/migrate.sh`

```
migrate.sh --host HOST --backup DIR [options]
```

| Flag | Type | Env | Default | Meaning |
|---|---|---|---|---|
| `--host HOST` | string | `HOST` | *(required)* | Target, already deployed to. |
| `--user USER` | string | `USER` | your login name | SSH user on the target. |
| `--backup DIR` | string | `BACKUP_DIR` | *(required)* | Backup directory to restore. |
| `--remote-backup` | bool | `REMOTE_BACKUP` | off | `DIR` is a path **on the target**; skip the upload. |
| `--replace` | bool | `REPLACE` | off | Replace target data that is already present. |
| `--keep-going` | bool | `KEEP_GOING` | off | Restore what is present instead of requiring every member. |
| `--dry-run` | bool | `DRY_RUN` | off | Print the plan; change nothing. It reads the target's state over SSH, and exits 1 where a real run would refuse. |
| — | string | `SSH_OPTS` | empty | Extra arguments for `ssh`. |

`migrate.sh` needs the local Prometheus unit: it waits for that Prometheus to be
ready, for up to 5 minutes. It stops all three units, restores, and starts them
again. It refuses
to touch a destination that is not empty unless `--replace` is given. A
deploy creates `poller/uploaded`, also with `--no-start`, so a migration onto a
deployed appliance needs `--replace`. The old directories are kept as
`<dir>.replaced`, and a `<dir>.replaced` from an earlier migration is deleted.

Exit status 0 means the restore finished, Prometheus is ready and all three
units are active. If the data was restored but one of these checks fails, the
script names what is not running and exits 1.

The uploaded backup stays in `/tmp` on the target. It holds SNMP credentials;
delete it when the migration is confirmed.

The backup directory is the format `netmon-backup` writes: a `manifest.json`,
a `checksums.sha256`, and `volumes/*.tar.gz`. Checksums are verified before
anything is stopped, and again after upload. A missing `volumes/*.tar.gz` part
also ends the run before anything is stopped, unless `--keep-going` is given.

```sh
# Migrate from a backup on this machine
make migrate HOST=monitor.example.com FROM=backups/premigration MIGRATE_ARGS=--replace

# The backup is already staged on the appliance
./scripts/migrate.sh --host monitor.example.com \
    --remote-backup --backup /var/backups/premigration --replace
```

## 4. Operating the installed services

These run on the appliance, not on the deploy host.

```sh
systemctl status go-netmon go-netmon-webui prometheus
systemctl restart go-netmon

journalctl -u go-netmon -f
journalctl -u go-netmon --since -1h

# Reload Prometheus scrape config without dropping the head block
curl -X POST http://127.0.0.1:9090/-/reload
```

The journal holds plain text lines, and JSON lines from the logger that
`logging` in `config.yaml` sets.

The `netmon` CLI is installed to `/usr/local/bin/netmon` alongside the
services; its own verbs are documented in [../cli/cli.md](../cli/cli.md).

## 5. Uninstalling

There is no `make uninstall`. Run these on the appliance as root:

```sh
systemctl disable --now go-netmon go-netmon-webui prometheus
rm /etc/systemd/system/{go-netmon,go-netmon-webui,prometheus}.service
systemctl daemon-reload
rm /usr/local/bin/{go-netmon,go-netmon-webui,netmon,netmon-backup,mib-importer,prometheus}
rm -r /usr/local/share/go-netmon
# Data and configuration are left in place. To remove them, after a backup:
#   rm -rf /var/lib/go-netmon /var/lib/prometheus /etc/go-netmon
#   userdel go-netmon && userdel prometheus
```
