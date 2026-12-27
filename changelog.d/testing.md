### Added

- **testing**: `make docker-run CMD="<command>"` runs a command in the locally built image. `make vuln`, `make gosec`, `make coverage-report` and `make toolchain-image` run or build one piece of the checks on its own. ([#36](../../issues/36))

### Changed

- **testing**: `make integration-test-mibs` replaces the three MIB parser integration targets; `RUN=<pattern>` selects single tests. ([#36](../../issues/36))

### Fixed

- **testing**: `make install-tools` also installs `govulncheck`, and `make vuln` finds it there without a change to `PATH`. The test targets allow each package 30 minutes; `GO_TEST_TIMEOUT` changes the limit. ([#36](../../issues/36))
- **testing**: `make clean-data` names the restore command as it is, `make restore FROM=<dir>`. ([#36](../../issues/36))
