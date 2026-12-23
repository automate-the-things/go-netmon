# go-netmon documentation index

> **Status: REFERENCE** · Scope: go-netmon · Last verified: 2026-12-23

Every page under `docs/`, by subject.

## Start here

- [SPEC.md](SPEC.md) — features, requirements and status
- [../ROADMAP.md](../ROADMAP.md) — the order of the work
- [architecture/system-architecture.md](architecture/system-architecture.md) — how the parts fit together
- [web-ui/user.md](web-ui/user.md) — using the web UI
- [cli/cli.md](cli/cli.md) — the `netmon` command
- [../CONTRIBUTING.md](../CONTRIBUTING.md) — development setup and pull requests
- [../SECURITY.md](../SECURITY.md) — reporting a vulnerability

## API and Go client

- [api/api.md](api/api.md) — HTTP API reference
- [api/sdk.md](api/sdk.md) — Go client

## Devices and polling

- [devices/user.md](devices/user.md) — managing devices
- [devices/engineering.md](devices/engineering.md) — device engineering
- [snmp-polling/engineering.md](snmp-polling/engineering.md) — polling, timeouts and unreachable devices
- [startup-sync/engineering.md](startup-sync/engineering.md) — how the poller reads its devices at start
- [snmp-walk/user.md](snmp-walk/user.md) — walking a device
- [snmp-credentials/architecture.md](snmp-credentials/architecture.md) — how credentials are held
- [snmp-credentials/engineering.md](snmp-credentials/engineering.md) — credential engineering

## MIBs

- [mibs/user.md](mibs/user.md) — importing and assigning MIBs
- [mibs/architecture.md](mibs/architecture.md) — architecture
- [mibs/api.md](mibs/api.md) — API
- [mibs/cli.md](mibs/cli.md) — `mib-importer`
- [mibs/engineering.md](mibs/engineering.md) — engineering

## Web UI and dashboards

- [web-ui/architecture.md](web-ui/architecture.md) — web UI architecture
- [web-ui/api.md](web-ui/api.md) — WebSocket protocol
- [web-ui/engineering.md](web-ui/engineering.md) — web UI engineering, with scaling and the timeout budget
- [dashboard-generation/user.md](dashboard-generation/user.md) — using generated dashboards
- [dashboard-generation/architecture.md](dashboard-generation/architecture.md) — dashboard architecture
- [dashboard-generation/cli.md](dashboard-generation/cli.md) — `mib-importer dashboard`
- [dashboard-generation/engineering.md](dashboard-generation/engineering.md) — dashboard engineering

## Metrics

- [metrics/user.md](metrics/user.md) — reading the export counters
- [metrics/architecture.md](metrics/architecture.md) — architecture, with export ordering
- [metrics/engineering.md](metrics/engineering.md) — names, labels, entity sensors and self metrics

## Deploy and operate

- [deployment/user.md](deployment/user.md) — deployment guide
- [deployment/cli.md](deployment/cli.md) — `make deploy` and `make migrate`
- [deployment/api.md](deployment/api.md) — deployment API
- [deployment/architecture.md](deployment/architecture.md) — deployment architecture and security posture
- [deployment/engineering.md](deployment/engineering.md) — deployment engineering
- [backup-restore/user.md](backup-restore/user.md) — backup and restore
- [backup-restore/cli.md](backup-restore/cli.md) — `netmon-backup`
- [backup-restore/architecture.md](backup-restore/architecture.md) — backup architecture
- [backup-restore/engineering.md](backup-restore/engineering.md) — archive layout and tests
- [config-export-import/user.md](config-export-import/user.md) — exporting and importing configuration
- [config-export-import/cli.md](config-export-import/cli.md) — export and import CLI
- [config-export-import/api.md](config-export-import/api.md) — export and import API
- [config-export-import/architecture.md](config-export-import/architecture.md) — export and import architecture
- [config-export-import/engineering.md](config-export-import/engineering.md) — export and import engineering
- [alarms/user.md](alarms/user.md) — alarms
- [alarms/api.md](alarms/api.md) — alarms API
- [logging/user.md](logging/user.md) — configuring logging
- [fips/engineering.md](fips/engineering.md) — FIPS 140-3 builds

## Develop

- [testing/engineering.md](testing/engineering.md) — the test suites, and what a test must prove
- [testing/test-plan.md](testing/test-plan.md) — what proves each feature, and which tests are missing
- [logging/engineering.md](logging/engineering.md) — the logging package
- [release/engineering.md](release/engineering.md) — cutting a release
- [reference/README.md](reference/README.md) — the SNMP and MIB RFCs the code uses
- [plans/](plans/) — implementation plans, one per issue
- [plans/2.md](plans/2.md) — one remote-write sender for readings and the catalog
- [plans/3.md](plans/3.md) — bounded, shared metric reads
- [plans/4.md](plans/4.md) — SNMP policy of the FIPS build
- [plans/15.md](plans/15.md) — signed SBOMs and licence checks
