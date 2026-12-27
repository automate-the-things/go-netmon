# Backup and restore architecture

> **Status: NORMATIVE** · Scope: `cmd/netmon-backup`, `internal/backup` · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

## Design

**Backups are cold.** A backup stops every service in the compose project,
copies the volumes, and starts the services that were running. It starts them
again on every exit path, also after an error or an interruption, unless
`--keep-stopped` is given. Downtime is the length of the copy.

When services do not start again, the backup is still completed. The command
then exits with status 1, and its error says that the backup is complete and
names the services that are down. Start them by hand. The safety backup of a
restore only warns, `could not start services again`, and the restore continues.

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
