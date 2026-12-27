### Added

- **testing**: `make docker-run CMD="<command>"` runs a command in the locally built image. `make vuln`, `make gosec`, `make coverage-report` and `make toolchain-image` run or build one piece of the checks on its own. ([#36](../../issues/36))

### Changed

- **testing**: `make integration-test-mibs` replaces the three MIB parser integration targets; `RUN=<pattern>` selects single tests. ([#36](../../issues/36))
