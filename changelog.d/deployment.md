### Changed

- **deployment**: `migrate.sh` exits non-zero when Prometheus does not become ready or a service is not active after the restore. It used to print "Migrated" and exit 0. ([#36](../../issues/36))

### Fixed

- **deployment**: `deploy.sh --no-start` installs and enables the units without starting them. It used to start the services. ([#36](../../issues/36))
- **deployment**: `migrate.sh` checks that every part of the backup is present before it stops a service, so an incomplete backup no longer leaves the target half restored. ([#36](../../issues/36))
- **deployment**: The installer names the unit that cannot be enabled and prints the error from `systemctl`, instead of ending with no message. ([#36](../../issues/36))
- **deployment**: `deploy.sh` removes its staging directory on the target when a deploy fails, not only when it succeeds. ([#36](../../issues/36))
