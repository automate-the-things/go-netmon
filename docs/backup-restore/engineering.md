# Backup and restore engineering

> **Status: NORMATIVE** · Scope: `cmd/netmon-backup`, `internal/backup` · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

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

## Tests

| Command | Covers |
|---|---|
| `make test` | `internal/backup` and `cmd/netmon-backup` against a fake runtime. No Docker. |
| `make integration-test` | `test/integration/backup_test.go` against a separate Docker daemon in the `dind` service. The host's daemon is never reachable. The tests fail when that daemon does not start, for example because the host cannot run a privileged container, or when the helper image cannot be loaded into it. They skip only when `go test` runs without the script and `DOCKER_HOST` is unset. |
| `make test-scripts` | The older `scripts/backup.sh` and `scripts/restore.sh`, which no other target calls. |
