### Fixed

- **backup-restore**: `netmon-backup restore` can restore and replace a MIB source tree that holds read-only directories without running as root. ([#36](../../issues/36))
- **backup-restore**: When stopping the stack for a backup fails partway, `netmon-backup` starts the services again that were running. ([#36](../../issues/36))
- **backup-restore**: `netmon-backup backup` exits with status 1 when the backup is complete but services are down after the restart, also when they exit shortly after their start, and the error names them. When Docker does not report their state, the error says that it is not verified. ([#36](../../issues/36))
- **backup-restore**: When a restore fails while it replaces data, the error of `netmon-backup` names the safety backup and says that the stack is stopped and the data may be partly replaced. ([#36](../../issues/36))
- **backup-restore**: `netmon-backup` refuses the home directory as the MIB source tree also when it is reached through a symbolic link. ([#36](../../issues/36))
- **backup-restore**: `netmon-backup restore` and `restore.sh` no longer delete a MIB source tree that holds only symbolic links or empty directories without `--allow-tree-overwrite` and a safety backup. ([#36](../../issues/36))
- **backup-restore**: A failed `verify-stack.sh capture` leaves an existing capture file unchanged, and `verify-stack.sh compare` refuses a file that is not a complete capture instead of reporting a match. ([#36](../../issues/36))
- **backup-restore**: `verify-stack.sh capture` fails when a request for the MIBs, profiles or assignments of a device fails, instead of recording that the device has none. ([#36](../../issues/36))
- **backup-restore**: `verify-stack.sh compare` no longer reports lost metric history when the history fills the search window and more than one hour passed between the two captures. ([#36](../../issues/36))
- **backup-restore**: `backup.sh` finishes the backup and records the logical export as unavailable when the web UI returns an empty or unexpected answer, instead of stopping before it writes the manifest and checksums. ([#36](../../issues/36))
- **backup-restore**: `backup.sh` records the logical export as unavailable when a request for a MIB assignment or for the profiles of a device fails, instead of recording that there is none. ([#36](../../issues/36))
- **backup-restore**: `backup.sh` exits with status 3 and names the services that are down when the backup is complete but the services could not be started again, instead of reporting success. `restore.sh` continues when only that restart failed after its safety backup, and stops every service that ran before or after that backup before it replaces data. ([#36](../../issues/36))
