### Fixed

- **backup-restore**: `netmon-backup restore` can restore and replace a MIB source tree that holds read-only directories without running as root. ([#36](../../issues/36))
- **backup-restore**: When stopping the stack for a backup fails partway, `netmon-backup` starts the services again that were running. ([#36](../../issues/36))
- **backup-restore**: When a restore fails while it replaces data, the error of `netmon-backup` names the safety backup and says that the stack is stopped and the data may be partly replaced. ([#36](../../issues/36))
- **backup-restore**: `netmon-backup` refuses the home directory as the MIB source tree also when it is reached through a symbolic link. ([#36](../../issues/36))
- **backup-restore**: `netmon-backup restore` no longer deletes a MIB source tree that holds only symbolic links or empty directories without `--allow-tree-overwrite` and a safety backup. ([#36](../../issues/36))
