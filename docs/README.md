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
- [CONFIG_SYNC.md](CONFIG_SYNC.md) — how the poller reads its devices at start
- [operations/walking-a-device.md](operations/walking-a-device.md) — walking a device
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
- [web-ui/engineering.md](web-ui/engineering.md) — web UI engineering, with the timeout budget
- [dashboard-generation/user.md](dashboard-generation/user.md) — using generated dashboards
- [dashboard-generation/architecture.md](dashboard-generation/architecture.md) — dashboard architecture
- [dashboard-generation/cli.md](dashboard-generation/cli.md) — `mib-importer dashboard`
- [dashboard-generation/engineering.md](dashboard-generation/engineering.md) — dashboard engineering

## Metrics

- [metrics/architecture.md](metrics/architecture.md) — architecture
- [metrics/engineering.md](metrics/engineering.md) — names, labels and catalog
- [metrics/entity-sensors.md](metrics/entity-sensors.md) — entity sensors and optical DOM
- [metrics/export-ordering.md](metrics/export-ordering.md) — export ordering
- [operations/export-health.md](operations/export-health.md) — reading the export counters

## Deploy and operate

- [deployment/user.md](deployment/user.md) — deployment guide
- [deployment/cli.md](deployment/cli.md) — `make deploy` and `make migrate`
- [deployment/api.md](deployment/api.md) — deployment API
- [deployment/architecture.md](deployment/architecture.md) — deployment architecture
- [deployment/engineering.md](deployment/engineering.md) — deployment engineering
- [operations/backup-restore.md](operations/backup-restore.md) — backup and restore
- [config-export-import/user.md](config-export-import/user.md) — exporting and importing configuration
- [config-export-import/cli.md](config-export-import/cli.md) — export and import CLI
- [config-export-import/api.md](config-export-import/api.md) — export and import API
- [config-export-import/architecture.md](config-export-import/architecture.md) — export and import architecture
- [config-export-import/engineering.md](config-export-import/engineering.md) — export and import engineering
- [operations/alarms.md](operations/alarms.md) — alarms
- [operations/scaling.md](operations/scaling.md) — scaling
- [operations/security-posture.md](operations/security-posture.md) — security posture
- [logging/user.md](logging/user.md) — configuring logging
- [fips/engineering.md](fips/engineering.md) — FIPS 140-3 builds

## Develop

- [testing/engineering.md](testing/engineering.md) — the test suites, and what a test must prove
- [logging/engineering.md](logging/engineering.md) — the logging package
- [operations/releasing.md](operations/releasing.md) — cutting a release
- [reference/README.md](reference/README.md) — the SNMP and MIB RFCs the code uses
- [plans/](plans/) — implementation plans, one per issue
