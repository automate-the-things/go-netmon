# Backup and restore architecture

> **Status: NORMATIVE** · Scope: `cmd/netmon-backup`, `internal/backup` · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

## Design

**Backups are cold.** A backup stops the services of the compose project that
have a running, restarting or paused container, copies the volumes, and starts
the services it stopped. It starts them again on every exit path, also after an
error or an interruption, unless `--keep-stopped` is given. Downtime is the
length of the copy.

A restore stops the same services. Docker can start a restarting container again at any moment,
and a paused one can be in the middle of a write. After a backup, a service that
was paused runs. A service that was restarting is named in a warning, because
the check below can meet a crash loop at a moment when it runs.

Three seconds after the start, the backup checks that the services run, so it
also sees one that exits shortly after its start. This wait is not part of the
downtime. The backup is completed in every case, but the command exits with
status 1 when:

- services are down. The error names them; start them by hand.
- the runtime does not answer the check. The error says that the state of the
  services is not verified and names them; look with `docker compose ps`.

Both errors give the path of the complete backup. The safety backup of a restore
only warns in both cases, and the restore continues.

The older `scripts/backup.sh` does not make this check. It ends with status 3,
not 1, when the backup is complete but the services stay down because starting
them failed.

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
`TestNothingBypassesTheContainment` and `TestNoArgumentVectorNamesAShell` check
this.

## Safety model

- The compose project is set by flag or environment, never taken from the
  working directory. Every compose call passes `-p` and `-f`.
- Volume names are derived as `<project>_<compose volume>`, never searched for.
- A volume is read or written only if its `com.docker.compose.project` label
  equals the project. Similar volumes without the label are reported and left
  alone.
- Services are stopped and started. `down` and `--remove-orphans` are never
  used.
