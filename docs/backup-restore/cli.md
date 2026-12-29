# Backup and restore CLI

> **Status: NORMATIVE** · Scope: `cmd/netmon-backup` · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

The tasks are in [user.md](user.md).

## `netmon-backup`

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
including for a restore without `--apply` and for a complete backup whose
services are down or not verified after the restart. Every command needs the compose file to
exist, `verify` included.

## Global flags

| Flag | Type | Environment | Default | Meaning |
|---|---|---|---|---|
| `--repo` | string | `NETMON_REPO_ROOT` | current directory | Directory holding `config.yaml` and the compose file. |
| `--compose-file` | string | `NETMON_COMPOSE_FILE` | `<repo>/docker-compose.yml` | Compose file of the stack. |
| `--project` | string | `NETMON_PROJECT` | `go-netmon` | Compose project. |
| `--mib-target` | string | `NETMON_MIB_MOUNT_TARGET` | `/app/mibs` | Container path that identifies the MIB tree. |
| `--helper-image` | string | `NETMON_HELPER_IMAGE` | `alpine:3.19` | Image that streams volume contents. |
| `--docker` | string | `DOCKER` | `docker` | Docker CLI. |
| `--webui-url` | string | `NETMON_WEBUI_URL` | `http://localhost:8082` | Web UI for the logical export. |
| `--no-logical` | bool | | off | Skip the logical export. |

## `backup`

Stops the stack, writes an archive and starts the services that were running.

| Flag | Type | Default | Meaning |
|---|---|---|---|
| `-o`, `--output` | string | `<repo>/backups` | Parent directory. The backup is a new directory in it, named by `--name`. |
| `-n`, `--name` | string | `netmon-<UTC timestamp>` | Backup name. A name that exists already is an error. |
| `--only`, `--skip` | string | all components | Comma-separated components. Use one or the other. |
| `--mib-tree` | string | from the compose file | MIB source directory, an absolute path. |
| `--keep-stopped` | bool | off | Leave the stack stopped afterwards. |

```sh
# Back up everything
netmon-backup backup

# Back up only the metric history, under a chosen name
netmon-backup backup --only metrics --name metrics-only
```

`make backup` passes `BACKUP_ARGS` through, for example
`make backup BACKUP_ARGS='--only metrics'`.

A backup that fails can leave an incomplete directory, which `verify` and
`restore` refuse. Delete it.

## `verify`

Checks an archive and changes nothing.

| Flag | Type | Default | Meaning |
|---|---|---|---|
| `-f`, `--from` | string | *(required)* | Backup directory. |

```sh
netmon-backup verify --from backups/netmon-<timestamp>
```

## `restore`

Prints the plan, or applies it with `--apply`.

| Flag | Type | `make restore` | Default | Meaning |
|---|---|---|---|---|
| `-f`, `--from` | string | `FROM=` | *(required)* | Backup directory. |
| `--apply` | bool | `YES=1` | off | Apply the plan. |
| `--verify-only` | bool | | off | Check the archive and stop. The exit status is 0 when it is sound. |
| `--only`, `--skip` | string | `RESTORE_ARGS=` | all components | Comma-separated components. Use one or the other. An unknown name is an error. |
| `--allow-tree-overwrite` | bool | `ALLOW_TREE_OVERWRITE=1` | off | Replace a populated MIB tree. |
| `--mib-tree` | string | `MIB_TREE=` | from the compose file | Restore the MIB tree to this directory, an absolute path. |
| `--no-safety-backup` | bool | | off | Do not back up the current state first. |
| `--force-project` | bool | | off | Accept an archive from another project. |

`NETMON_MIB_TREE`, when set, overrides `--mib-tree` for both commands.

```sh
# Print the plan, change nothing (exits 1)
netmon-backup restore --from backups/netmon-<timestamp>

# Apply it
netmon-backup restore --from backups/netmon-<timestamp> --apply
```

Examples of a partial restore are in [user.md](user.md#restore-a-part).
