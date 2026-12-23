# Backup and restore

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

`netmon-backup` backs up a go-netmon Docker Compose stack, verifies an archive
and restores it. It does not work on a native systemd install; see
[deployment](../deployment/architecture.md#7-what-this-feature-does-not-do).

```
make backup                                   # back everything up
make backup-verify FROM=backups/netmon-...    # check an archive, change nothing
make restore FROM=backups/netmon-...          # print the plan, change nothing
make restore FROM=backups/netmon-... YES=1    # restore
make restore FROM=backups/netmon-... YES=1 ALLOW_TREE_OVERWRITE=1
                                              # also replace a populated MIB tree
make restore-help                             # explain the restore flags
```

An archive holds SNMP credentials in clear text, and its files are world
readable. Restrict the directory that holds it.

## Design

**Backups are cold.** A backup stops every service in the compose project,
copies the volumes, and starts the services that were running. It starts them
again on every exit path. Downtime is the length of the copy.

There is no hot mode. A live copy of a Pebble store or of a Prometheus TSDB can
be corrupt without showing it. Stopping the whole project also gives one
consistency point across volumes: device records in one volume refer to MIB
files in another.

**The archive is physical.** Volume contents are what a restore applies. The
logical export beside them is for reading and comparison, and a restore never
applies it. To move configuration between instances, use
[config export and import](../config-export-import/architecture.md).

**File access is contained.** `netmon-backup` opens every host path relative to
a directory handle (`os.Root`), so a path that leaves the chosen directory is
refused by the kernel. It never passes a command line to a shell.
`TestNothingBypassesTheContainment` checks both.

## What is backed up

| Component | Where it lives | Contents |
|---|---|---|
| `config` | files beside the compose file | `config.yaml`, `prometheus.yml` |
| `mibs` | a host directory bind-mounted at `/app/mibs` | MIB source tree |
| `webui` | `<project>_webui-data` | devices, profiles, MIB assignments, MIB catalog |
| `poller` | `<project>_go-netmon-data` | poller MIB store, uploaded MIB files |
| `metrics` | `<project>_prometheus-data` | all metric history |
| `grafana` | `<project>_grafana-data` | Grafana database and dashboards |

Not backed up: Docker images (names and ids are recorded), `docker-compose.yml`
(copied to `config/reference/` and never restored), Grafana provisioning,
generated dashboards, container logs, and volumes without the project's compose
label.

### The MIB source tree

The host directory is read from the compose bind mount whose target is
`/app/mibs`.

- `docker-compose.yml` mounts none. The backup logs that MIB sources live in the
  `go-netmon-data` volume and leaves the `mibs` component out.
- `docker-compose.prod.yml` mounts `./mibs`. The tree is archived.
- If two services mount different directories there, the backup is refused.
- An empty tree is an error. Pass `--skip mibs`.
- `--mib-tree DIR` names the directory explicitly.

Restoring `mibs` empties the destination and then extracts into it. If the
destination holds files, the restore needs `--allow-tree-overwrite` as well as
`--apply`, and refuses before it stops anything otherwise. Both backup and
restore refuse destinations such as `/`, `/usr`, `$HOME` and the repository
root.

### Logical export

Before it stops the stack, a backup reads the web UI's REST API into `logical/`,
for at most 2 minutes. The manifest records `ok`, `unavailable` (the web UI did
not answer) or `skipped` (`--no-logical`). The backup continues in every case.

## Archive layout

A backup is a directory:

```
backups/netmon-<UTC timestamp>/
├── manifest.json               what was backed up, when, from what
├── checksums.sha256            SHA-256 of every other file
├── config/
│   ├── config.yaml
│   ├── prometheus.yml
│   └── reference/docker-compose.yml
├── logical/
│   ├── devices.json
│   ├── profiles.json
│   ├── mibs.json
│   ├── device-mibs.json
│   ├── profile-mibs.json
│   └── poller-config.json
├── trees/mibs.tar.gz           restores to a host directory
└── volumes/{webui,poller,metrics,grafana}.tar.gz
```

| Manifest field | Purpose |
|---|---|
| `schema_version` | `2`. A restore refuses a newer schema and accepts 1, which has no `trees`. |
| `backup_name`, `created_at`, `created_by`, `tool` | Provenance. |
| `consistency` | `cold-offline`. |
| `components` | The components in the archive. |
| `compose` | `project`, `file`, `file_sha256`, `volumes`. A restore refuses another project. |
| `images[]` | `service`, `image`, `image_id`. A restore reports differences. |
| `volumes[]` | `component`, `compose_volume`, `docker_volume`, `member`, `bytes`, `entries`, `sha256`. |
| `trees[]` | `component`, `source_path`, `mount_target`, `member`, `bytes`, `entries`, `files`, `source_bytes`, `sha256`. |
| `config_files[]` | `path`, `sha256`, `restorable`. |
| `logical` | `status`, `counts`. |
| `host` | `docker_version`, `compose_version`. |

## Restore

A restore runs these checks in order. Until the last one passes, it changes
nothing.

1. **Archive.** The manifest parses, `checksums.sha256` matches, and every
   member matches its recorded size and SHA-256 and decompresses to its recorded
   entry count.
2. **Project.** `compose.project` equals the target project.
   `--force-project` overrides.
3. **Ownership.** The project holds no container that the compose file did not
   create, and every volume carries the project's compose label.
4. **Compatibility.** The compose file defines every volume that is needed.
   Image differences are a warning.
5. **Confirmation.** Without `--apply` the plan is printed and the command exits
   non-zero.
6. **MIB tree gate.** See above.
7. **Safety backup.** The components about to be replaced are backed up as
   `pre-restore-<UTC timestamp>`. If that fails, the restore stops.
   `--no-safety-backup` skips it.

It then stops the stack, empties and refills each volume, and starts the stack.
Files that the archive does not hold do not survive.

**If a step fails after the stack is stopped, the stack stays stopped and
volumes may be partly replaced.** Restore again, from the same archive or from
the safety backup.

Restoring `webui` without `poller`, or the reverse, prints a warning: device
assignments in one refer to MIB files in the other.

## Command reference

`make build-backup` builds `bin/netmon-backup`, a static binary. It needs the
`docker` CLI with Compose and the helper image. Keep a copy of the binary with
your backups, and make sure the helper image can be pulled or is loaded on the
recovery host.

```
netmon-backup backup  [flags]
netmon-backup verify  --from DIR
netmon-backup restore --from DIR [--apply] [flags]
```

The exit status is 0 on success, 130 when interrupted, and 1 otherwise,
including for a restore without `--apply`.

### Global flags

| Flag | Environment | Default | Meaning |
|---|---|---|---|
| `--repo` | `NETMON_REPO_ROOT` | current directory | Directory holding `config.yaml` and the compose file. |
| `--compose-file` | `NETMON_COMPOSE_FILE` | `<repo>/docker-compose.yml` | Compose file of the stack. |
| `--project` | `NETMON_PROJECT` | `go-netmon` | Compose project. |
| `--mib-target` | `NETMON_MIB_MOUNT_TARGET` | `/app/mibs` | Container path that identifies the MIB tree. |
| `--helper-image` | `NETMON_HELPER_IMAGE` | `alpine:3.19` | Image that streams volume contents. |
| `--docker` | `DOCKER` | `docker` | Docker CLI. |
| `--webui-url` | `NETMON_WEBUI_URL` | `http://localhost:8082` | Web UI for the logical export. |
| `--no-logical` | | off | Skip the logical export. |

### `backup`

| Flag | Default | Meaning |
|---|---|---|
| `-o`, `--output` | `<repo>/backups` | Directory to create the backup in. |
| `-n`, `--name` | `netmon-<UTC timestamp>` | Backup name. |
| `--only`, `--skip` | all components | Comma-separated components. Use one or the other. |
| `--mib-tree` | from the compose file | MIB source directory. |
| `--keep-stopped` | off | Leave the stack stopped afterwards. |

`make backup` passes `BACKUP_ARGS` through, for example
`make backup BACKUP_ARGS='--only metrics'`.

### `restore`

| Flag | `make restore` | Meaning |
|---|---|---|
| `-f`, `--from` | `FROM=` | Backup directory. Required. |
| `--apply` | `YES=1` | Apply the plan. |
| `--verify-only` | | Check the archive and stop. |
| `--only`, `--skip` | `RESTORE_ARGS=` | Comma-separated components. An unknown name is an error. |
| `--allow-tree-overwrite` | `ALLOW_TREE_OVERWRITE=1` | Replace a populated MIB tree. |
| `--mib-tree` | `MIB_TREE=` | Restore the MIB tree to this directory. |
| `--no-safety-backup` | | Do not back up the current state first. |
| `--force-project` | | Accept an archive from another project. |

`NETMON_MIB_TREE`, when set, overrides `--mib-tree` for both commands.

```sh
# Roll back configuration, keep the metric history
netmon-backup restore --from backups/netmon-... --skip metrics --apply

# Recover only the metric history
netmon-backup restore --from backups/netmon-... --only metrics --apply

# Unpack the MIB tree somewhere else to look at it
netmon-backup restore --from backups/netmon-... --only mibs --apply --mib-tree /srv/mibs-check
```

## Safety model

- The compose project is set by flag or environment, never taken from the
  working directory. Every compose call passes `-p` and `-f`.
- Volume names are derived as `<project>_<compose volume>`, never searched for.
- A volume is read or written only if its `com.docker.compose.project` label
  equals the project. Similar volumes without the label are reported and left
  alone.
- Services are stopped and started. `down` and `--remove-orphans` are never
  used.

## Full redeploy and restore

```bash
# 1. Record the current state, and back up.
scripts/verify-stack.sh capture before.json
make backup

# 2. Check the archive before destroying anything.
make backup-verify FROM=backups/netmon-<timestamp>

# 3. Tear down, including the volumes.
docker compose -p go-netmon -f docker-compose.yml down -v

# 4. Redeploy.
docker compose -p go-netmon -f docker-compose.yml up -d

# 5. Review the plan, then apply it.
make restore FROM=backups/netmon-<timestamp>
make restore FROM=backups/netmon-<timestamp> YES=1

# 6. Compare.
scripts/verify-stack.sh capture after.json
make stack-verify BEFORE=before.json AFTER=after.json
```

The comparison fails if the configuration differs or if the oldest retained
sample moved forward. It reports metric counts without comparing them, because
a running stack keeps collecting.

The web UI serves nothing until its MIB catalog is loaded. On a cold catalog
the container can report `unhealthy` until then.

`scripts/verify-stack.sh` needs `jq` and `curl` and reads:

| Variable | Default | Purpose |
|---|---|---|
| `NETMON_WEBUI_URL` | `http://localhost:8082` | Web UI. |
| `NETMON_PROM_URL` | `http://localhost:9091` | Prometheus. |
| `NETMON_HISTORY_LOOKBACK_DAYS` | `30` | Window searched for the oldest sample. |

## Restoring onto a new host

A restore creates missing volumes through `docker compose up --no-start`, which
gives them the labels it checks for. Do not create them by hand.

```bash
git clone https://github.com/jeremyhahn/go-netmon.git && cd go-netmon
mkdir -p backups && cp -r /path/to/netmon-<timestamp> backups/
cp backups/netmon-<timestamp>/config/config.yaml .   # Compose mounts it
docker compose -p go-netmon -f docker-compose.yml up -d
make restore FROM=backups/netmon-<timestamp> YES=1
```

If the backup came from another project name, set `NETMON_PROJECT` to that name
or pass `--force-project` in `RESTORE_ARGS`.

## Tests

| Command | Covers |
|---|---|
| `make test` | `internal/backup` and `cmd/netmon-backup` against a fake runtime. No Docker. |
| `make integration-test` | `test/integration/backup_test.go` against a separate Docker daemon in the `dind` service. The host's daemon is never reachable. The tests skip where a privileged container cannot start. |
| `make test-scripts` | The older `scripts/backup.sh` and `scripts/restore.sh`, which no other target calls. |
