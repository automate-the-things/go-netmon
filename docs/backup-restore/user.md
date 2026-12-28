# Backup and restore

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

`netmon-backup` backs up a go-netmon Docker Compose stack, verifies an archive
and restores it. It does not work on a native systemd install; see
[deployment](../deployment/architecture.md#7-what-this-feature-does-not-do).
Every flag is in [cli.md](cli.md), and the design is in
[architecture.md](architecture.md).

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

**A backup stops the stack** for as long as the copy takes, and starts the
services it stopped again. A service that was paused runs afterwards, and a
service that was already in a restart loop is named in a warning. If services are down afterwards, the command
exits with status 1 and names them; the backup is complete. Start them by hand:
`docker compose -p go-netmon -f docker-compose.yml up -d`. If the error says that
their state is not verified, look first:
`docker compose -p go-netmon -f docker-compose.yml ps`.

## What is backed up

| Component | Where it lives | Contents |
|---|---|---|
| `config` | files in the repository root (`--repo`) | `config.yaml`, `prometheus.yml` |
| `mibs` | a host directory bind-mounted at `/app/mibs` | MIB source tree |
| `webui` | `<project>_webui-data` | devices, profiles, MIB assignments, MIB catalog |
| `poller` | `<project>_go-netmon-data` | poller MIB store, uploaded MIB files |
| `metrics` | `<project>_prometheus-data` | all metric history |
| `grafana` | `<project>_grafana-data` | Grafana database and dashboards |

Not backed up: Docker images (names and ids are recorded), `docker-compose.yml`
(copied to `config/reference/` and never restored), Grafana provisioning,
generated dashboards, container logs, and volumes without the project's compose
label.

A missing config file is a warning. A missing volume is an error. Config files
are copied into every backup; when `config` is not selected they are marked as
not restorable.

### The production compose file

`docker-compose.prod.yml` defines only the `prometheus-data` and `grafana-data`
volumes, so a full backup of that stack is refused. Leave the other two out. The
compose file does not load without `NETMON_VERSION`, the release the stack runs:

```
NETMON_VERSION=<version> netmon-backup backup --compose-file docker-compose.prod.yml --skip webui,poller
```

### The MIB source tree

The host directory is read from the compose bind mount whose target is
`/app/mibs`.

- `docker-compose.yml` mounts none. The backup logs that MIB sources live in the
  `go-netmon-data` volume and leaves the `mibs` component out.
- `docker-compose.prod.yml` mounts `./mibs`. The tree is archived.
- If two services mount different directories there, the backup is refused.
- An empty tree is an error. Pass `--skip mibs`.
- `--mib-tree DIR` names the directory explicitly. The path must be absolute.

To restore an archive that holds `mibs` with a compose file that mounts no MIB
tree, pass `--mib-tree DIR` or `--skip mibs`.

Restoring `mibs` empties the destination and then extracts into it. If the
destination holds anything, also only links or empty directories, the restore
needs `--allow-tree-overwrite` as well as `--apply`. Without it, the restore
refuses before it stops anything. Both backup and restore refuse directories
such as `/`, `/usr`, `$HOME` and the repository root.

### Logical export

Before it stops the stack, a backup reads the web UI's REST API into `logical/`,
for at most 2 minutes. The manifest records `ok`, `unavailable` (the export
failed, for example because the web UI did not answer) or `skipped`
(`--no-logical`). The backup continues in every case.

## Restore

A restore runs these checks in order. Until the last one passes, it changes
nothing.

1. **Archive.** The manifest parses, `checksums.sha256` matches, and every
   member matches its recorded size and SHA-256 and decompresses to its recorded
   entry count.
2. **Project.** `compose.project` equals the target project.
   `--force-project` overrides.
3. **Ownership.** The project holds no container that the compose file did not
   create, and every volume that exists carries the project's compose label.
4. **Compatibility.** The compose file defines every volume that is needed.
   Image differences are a warning.
5. **Confirmation.** Without `--apply` the plan is printed and the command exits
   non-zero.
6. **MIB tree gate.** See above.
7. **Safety backup.** The components about to be replaced are backed up as
   `pre-restore-<UTC timestamp>`. This stops the stack and starts it again. If it
   fails, the restore stops. It leaves out a component that is empty or missing.
   `--no-safety-backup` skips it.

It then stops the stack, empties and refills each volume, and starts every
service of the compose file, also when the stack was stopped before.
Files that the archive does not hold do not survive.

**If a step fails after the stack is stopped, the stack stays stopped and
volumes may be partly replaced.** Restore again, from the same archive or from
the safety backup.

Restoring `webui` without `poller`, or the reverse, prints a warning: device
assignments in one refer to MIB files in the other.

### Restore a part

```sh
# Roll back configuration, keep the metric history
netmon-backup restore --from backups/netmon-... --skip metrics --apply

# Recover only the metric history
netmon-backup restore --from backups/netmon-... --only metrics --apply

# Unpack the MIB tree somewhere else to look at it (restarts the stack)
netmon-backup restore --from backups/netmon-... --only mibs --apply --mib-tree /srv/mibs-check
```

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
sample moved forward by more than one hour. When the history fills the searched
window, the hour counts from the start of the window of the later capture. The
comparison reports metric counts without comparing them, because a running stack
keeps collecting.

A capture fails when the web UI does not answer a request for the configuration.
A failed capture leaves an existing file unchanged.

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
