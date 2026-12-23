# Backup and restore CLI

> **Status: NORMATIVE** · Scope: `cmd/netmon-backup` · Last verified: 2026-12-23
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
including for a restore without `--apply`. Every command needs the compose file to
exist, `verify` included.

## Global flags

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

## `backup`

Stops the stack, writes an archive and starts the services that were running.

| Flag | Default | Meaning |
|---|---|---|
| `-o`, `--output` | `<repo>/backups` | Directory to create the backup in. |
| `-n`, `--name` | `netmon-<UTC timestamp>` | Backup name. |
| `--only`, `--skip` | all components | Comma-separated components. Use one or the other. |
| `--mib-tree` | from the compose file | MIB source directory. |
| `--keep-stopped` | off | Leave the stack stopped afterwards. |

`make backup` passes `BACKUP_ARGS` through, for example
`make backup BACKUP_ARGS='--only metrics'`.

## `verify`

Checks the archive given by `--from` (`-f`) and changes nothing.

```sh
netmon-backup verify --from backups/netmon-<timestamp>
```

## `restore`

Prints the plan, or applies it with `--apply`.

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

Examples of a partial restore are in [user.md](user.md#restore-a-part).
