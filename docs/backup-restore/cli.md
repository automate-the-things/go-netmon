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
| `-n`, `--name` | string | `netmon-<UTC timestamp>` | Backup name. |
| `--only`, `--skip` | string | all components | Comma-separated components. Use one or the other. |
| `--mib-tree` | string | from the compose file | MIB source directory. |
| `--keep-stopped` | bool | off | Leave the stack stopped afterwards. |

`make backup` passes `BACKUP_ARGS` through, for example
`make backup BACKUP_ARGS='--only metrics'`.

## `verify`

Checks the archive given by `--from` (`-f`) and changes nothing.

```sh
netmon-backup verify --from backups/netmon-<timestamp>
```

## `restore`

Prints the plan, or applies it with `--apply`.

```sh
netmon-backup restore --from backups/netmon-<timestamp>
netmon-backup restore --from backups/netmon-<timestamp> --apply
```

| Flag | Type | Default | `make restore` | Meaning |
|---|---|---|---|---|
| `-f`, `--from` | string | required | `FROM=` | Backup directory. Required. |
| `--apply` | bool | off | `YES=1` | Apply the plan. |
| `--verify-only` | bool | off | | Check the archive and stop. |
| `--only`, `--skip` | string | all components | `RESTORE_ARGS=` | Comma-separated components. An unknown name is an error. |
| `--allow-tree-overwrite` | bool | off | `ALLOW_TREE_OVERWRITE=1` | Replace a populated MIB tree. |
| `--mib-tree` | string | none | `MIB_TREE=` | Restore the MIB tree to this directory. |
| `--no-safety-backup` | bool | off | | Do not back up the current state first. |
| `--force-project` | bool | off | | Accept an archive from another project. |

`NETMON_MIB_TREE`, when set, overrides `--mib-tree` for both commands.

Examples of a partial restore are in [user.md](user.md#restore-a-part).
