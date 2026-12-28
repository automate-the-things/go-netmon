### Changed

- **BREAKING** deployment: `docker-compose.prod.yml` runs Prometheus v3.14.0 instead of v2.45.0, which cannot read a volume that version 3 has written. Before you start an existing stack with the new file, back it up and verify the backup, as `docs/deployment/user.md` describes under "Upgrading Prometheus from version 2 to version 3". ([#123](../../issues/123))
- **deployment**: `migrate.sh` exits non-zero when Prometheus does not become ready or a service is not active after the restore. It used to print "Migrated" and exit 0. ([#36](../../issues/36))

### Fixed

- **deployment**: `deploy.sh --no-start` installs and enables the units without starting them. It used to start the services. ([#36](../../issues/36))
- **deployment**: `migrate.sh` checks that every part of the backup is present before it stops a service, so an incomplete backup no longer leaves the target half restored. ([#36](../../issues/36))
- **deployment**: The installer names the unit that cannot be enabled and prints the error from `systemctl`, instead of ending with no message. ([#36](../../issues/36))
- **deployment**: `deploy.sh` removes its staging directory on the target when a deploy fails, not only when it succeeds. ([#36](../../issues/36))
