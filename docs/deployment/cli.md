# Deployment — CLI

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

`HOST` is the appliance's hostname or address. `USER` is an SSH account on it
that can `sudo` without a password prompt. The appliance is x86-64.

## 1. `make` targets

| Target | What it does |
|---|---|
| `make deploy HOST=… [USER=…]` | Build, ship, install, enable and start. |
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

| Flag | Env | Type | Default | Meaning |
|---|---|---|---|---|
| `--host HOST` | `HOST` | string | *(required)* | Target hostname or address. |
| `--user USER` | `USER` | string | your login name | SSH user on the target. |
| `--with-prometheus` | `WITH_PROMETHEUS` | bool | off | Also install Prometheus. |
| `--prometheus-bin PATH` | `PROMETHEUS_BIN` | string | `dist/prometheus` | Binary to ship. Implies `--with-prometheus`. |
| `--skip-build` | `SKIP_BUILD` | bool | off | Use the binaries already in `bin/`. |
| `--force-config` | `FORCE_CONFIG` | bool | off | Replace `config.yaml` and `prometheus.yml` on the target. |
| `--no-start` | `NO_START` | bool | off | Currently has no effect on the services, which are started; it only skips the final check. |
| `--dry-run` | `DRY_RUN` | bool | off | Print the plan; change nothing. |
| — | `SSH_OPTS` | string | empty | Extra arguments for `ssh`. |
| — | `WEBUI_READY_TIMEOUT` | int | `900` | Seconds to wait for the web UI to answer 200. |

| Exit | Meaning |
|---|---|
| 0 | Every unit is active and the web UI answers 200. With `--dry-run` or `--no-start`: the steps finished; the services were not checked. |
| 1 | A step failed. The last 30 journal lines of each failed unit go to stderr. |
| 2 | Usage error. |

A dry run contacts no host. With `--with-prometheus` it still needs the
Prometheus binary, so run `make prometheus-bin` first.

```sh
# First deployment of a self-contained appliance
make prometheus-bin
make deploy HOST=monitor.example.com USER=ops

# Redeploy new binaries, leaving configuration alone
make deploy HOST=monitor.example.com USER=ops

# Deploy without waiting for the final check; the services are still started
./scripts/deploy.sh --host monitor.example.com --user ops --with-prometheus --no-start

# Deploy against a Prometheus that lives elsewhere
make deploy HOST=monitor.example.com USER=ops WITH_PROMETHEUS=
```

## 3. `scripts/migrate.sh`

```
migrate.sh --host HOST --backup DIR [options]
```

| Flag | Env | Type | Default | Meaning |
|---|---|---|---|---|
| `--host HOST` | `HOST` | string | *(required)* | Target, already deployed to. |
| `--user USER` | `USER` | string | your login name | SSH user on the target. |
| `--backup DIR` | `BACKUP_DIR` | string | *(required)* | Backup directory to restore. |
| `--remote-backup` | `REMOTE_BACKUP` | bool | off | `DIR` is a path **on the target**; skip the upload. |
| `--replace` | `REPLACE` | bool | off | Overwrite target data that is already present. |
| `--keep-going` | `KEEP_GOING` | bool | off | Restore what is present instead of requiring every member. |
| `--dry-run` | `DRY_RUN` | bool | off | Print the plan; change nothing. It reads the target's state over SSH. |
| — | `SSH_OPTS` | string | empty | Extra arguments for `ssh`. |

`migrate.sh` stops all three units, restores, and starts them again. It refuses
to touch a destination that is not empty unless `--replace` is given. A
`make deploy` starts the services, which creates data, so a migration onto a
deployed appliance needs `--replace`. The old directories are kept as
`<dir>.replaced`.

Exit status 0 means the restore finished. It does not mean every unit is
active; check the unit states it prints.

The uploaded backup stays in `/tmp` on the target. It holds SNMP credentials;
delete it when the migration is confirmed.

The backup directory is the format `netmon-backup` writes: a `manifest.json`,
a `checksums.sha256`, and `volumes/*.tar.gz`. Checksums are verified before
anything is stopped, and again after upload.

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

journalctl -u go-netmon -f              # logs are JSON on stdout
journalctl -u go-netmon --since -1h

# Reload Prometheus scrape config without dropping the head block
curl -X POST http://127.0.0.1:9090/-/reload
```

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
