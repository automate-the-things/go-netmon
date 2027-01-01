# go-netmon specification

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

## Purpose

go-netmon is a standalone SNMP network monitor and a central aggregator for network telemetry.
It polls devices over SNMP, imports MIBs, and serves a web UI, an HTTP API and the `netmon` CLI over the collected state.
It keeps its own state in PebbleDB and writes every sample to Prometheus by remote-write.
The system overview is [architecture/system-architecture.md](architecture/system-architecture.md).

## Boundaries

- Owns SNMP polling, MIB import, device and profile configuration, and the dashboards built from them.
- Stays the central aggregator for network telemetry.
- Never monitors hosts or processes; go-sysmon owns that.
- Never stores or queries metrics itself; Prometheus does, and go-netmon does not start without a remote-write URL.
- Uses PebbleDB directly; it does not move to go-qrdb without a recorded architecture decision.
- Depends on one stack library, [go-enclave](https://github.com/jeremyhahn/go-enclave), which seals SNMP credentials in memory. Builds toward no integration with go-trusted-platform until that design is decided.
- Serves TLS 1.3 itself and needs no proxy in front (`tls13-only`), and its web UI and API serve only callers who signed in (`sign-in`). Until both rows are built it runs behind a trusted network ([deployment/architecture.md](deployment/architecture.md#6-security-posture)).
- Does not cluster, or roll back a failed deploy ([deployment/architecture.md](deployment/architecture.md) §7).

## Features

| Feature | Status | Requirements | Detail |
|---|---|---|---|
| snmp-polling | shipped | Polls each enabled device on its own interval over SNMPv1, v2c or v3, in parallel across devices. A poll that fails is reported as a failed poll, and an unreachable device is reported as unreachable. An unreachable device is polled less often, up to every 15 minutes, until it answers. One device is owned by one worker at a time. | [snmp-polling/](snmp-polling/engineering.md) |
| web-ui | shipped | Serves the device, profile and MIB management pages and a live dashboard. The browser subscribes per tab over a WebSocket; FIPS builds have no live stream. A table's row selection filters that table's charts. | [web-ui/](web-ui/) |
| dashboard-generation | shipped | Builds a device's panels from the metrics it reports and the metric catalog, grouped by assigned MIB. Generates Grafana dashboard files per MIB module from the MIB store. | [dashboard-generation/](dashboard-generation/) |
| deployment | shipped | Deploys the poller, the web UI and Prometheus as native systemd services onto a host with SSH, sudo and systemd. The web UI unit reports active only when it is serving. Migrates a containerised deployment by copying it, leaving the source untouched. | [deployment/](deployment/) |
| backup-restore | shipped | Backs up a deployed stack's volumes and config, verifies an archive without changing anything, and restores it. Restore prints its plan unless confirmed, and overwrites a MIB tree only with a second flag. | [backup-restore/](backup-restore/) |
| release | shipped | Cuts alpha, release-candidate and final releases with `make` targets and a release workflow, with changes recorded in `changelog.d`. A release publishes Linux amd64 and arm64 archives (ordinary and FIPS), `SHA256SUMS`, a CycloneDX SBOM, build provenance attestations and multi-arch container images. Every binary reports the version it was built from. | [release/](release/) |
| alarms | shipped | Raises an alarm in the web UI for each series a configured PromQL rule returns. A rule has a severity and an optional hold time. A rule that cannot be evaluated is reported. | [alarms/](alarms/) |
| snmp-walk | shipped | Tests SNMP access to a device, stored or not. Walks a device's subtree on request, from the CLI or the API, and names each object an imported MIB describes. A walk stops at an object limit. | [snmp-walk/](snmp-walk/) |
| series-cost | shipped | Estimates how many series a MIB adds to a device before it is enabled. The CLI refuses a costly MIB unless confirmed. | [cli/cli.md](cli/cli.md#series-cost) |
| cli | shipped | The `netmon` command manages devices, MIBs, profiles and configuration through the HTTP API. The Go client in `pkg/client` is public and backs it. | [cli/cli.md](cli/cli.md), [Go client](api/sdk.md) |
| logging | shipped | Writes structured logs at a configured level, as JSON or text, to standard output or a file. A bad logging setting stops the poller from starting; the web UI warns and uses the defaults. | [logging/user.md](logging/user.md), [logging/engineering.md](logging/engineering.md) |
| devices | in progress | Registers, updates and deletes SNMP devices through the API. A device the poller already holds counts as registered. Deleting a device stops its poller before removing it from storage, and reports a failure. A device's enabled flag is settable from the UI and the API. | [devices/](devices/) |
| startup-sync | in progress | The poller reads its devices and MIBs from the web UI at start, for every SNMP version. Later changes reach it through the poller control API. | [startup-sync/](startup-sync/) |
| mibs | in progress | Imports MIB modules from files, including a file whose name differs from its module name. A restart parses a module again only when its file has changed. A module with unresolved IMPORTS loads degraded, and the parser, the import API and `netmon mib validate` report it. A module assigned to a device is loaded on demand. | [mibs/](mibs/) |
| config-export-import | in progress | Exports devices, profiles and per-assignment rules as one archive and imports it, showing the change before applying it. The export carries the MIB sources, with each source path derived at read time. An export holds community strings and is written mode 0600. An import keeps stored SNMPv3 credentials. | [config-export-import/](config-export-import/) |
| snmp-credentials | in progress | The poller holds SNMP credentials sealed with go-enclave and opens them only during a request. No API response returns a credential, and credentials are encrypted at rest ([#1](../../../issues/1)). | [snmp-credentials/](snmp-credentials/) |
| fips | in progress | Builds with the `fips` tag on the Go Cryptographic Module v1.26.0 and runs under `fips140=only`; the tests also run on `latest` ([#136](../../../issues/136)). Refuses MD5, SHA-1 and DES. Refuses SNMPv1 and v2c, and supports SNMPv3 `authPriv` ([#4](../../../issues/4)). | [fips/engineering.md](fips/engineering.md) |
| tls13-only | planned | Every connection a go-netmon program accepts is TLS 1.3, which the program serves itself: the web UI with its API, the poller's control API and the poller's metrics endpoint. The poller and the web UI know each other by certificate, and each refuses a peer that does not present the one it expects. Every TLS connection a program makes is TLS 1.3 too. Both follow the handbook's TLS standard (`software/conventions/tls.md`), applied in place because the project takes no TLS constructor from a layer below. The clients are the remote-write sender, the Prometheus queries, the web UI's client of the poller, the poller's client of the web UI, the MIB downloader, the backup tool and the Go client. One package builds the TLS configuration. No setting, flag, API field, environment variable or build tag selects a version. A peer that cannot speak TLS 1.3 is refused with a typed error that names it, and an `https` address never falls back to a lower version or to plaintext. The hybrid post-quantum key-exchange groups are offered first by default. Acceptance: each of these clients refuses a server that offers only TLS 1.2; each listener refuses a client that offers only TLS 1.2 and answers no request in plaintext; the control API refuses a caller without the web UI's certificate; CI fails a change that breaks a rule ([#137](../../../issues/137)). | none |
| sign-in | planned | The web UI and the management API answer only a caller who has signed in; the `netmon` CLI and the Go client sign in too. The health check alone answers without it. A session ends when the user signs out or after a set time. Acceptance: a test calls every route of the API without a session and is refused on each but the health check. The plan page names the sign-in methods. | none |
| metrics | in progress | Writes samples to Prometheus by remote write in bounded batches. A sample older than one already sent does not reject its batch. Export counters exist from start, so alerts can fire. One sender is the only writer to the endpoint ([#2](../../../issues/2)). Entity sensor metadata is kept for one poll only. | [metrics/](metrics/) |
| api | in progress | Serves device, MIB, profile, alarm and configuration state over HTTP to the web UI and the CLI. Endpoints serve poller-updated state rather than querying per request ([#3](../../../issues/3)). Only the SNMP test and walk endpoints contact a device during a request. | [api/](api/) |
| ci | in progress | `make security` scans dependencies with trivy as well as the linked standard library. Every CI template file is current ([#12](../../../issues/12)). No job path prunes a shared Docker daemon ([#10](../../../issues/10)). | [testing/engineering.md](testing/engineering.md) |
| testing | shipped | Unit tests need no Docker. The integration suite builds its volume helper image and runs production's Prometheus major version. Browser specs run against a throwaway stack. No test touches a production device. | [testing/engineering.md](testing/engineering.md) |
| docs | in progress | Every page carries a status banner and a `Last verified:` stamp, and the docs index lists every page. SPEC.md and ROADMAP.md agree. | none |
| docs-match-main | planned | The SPEC statuses, every docs/<feature>/ folder, the README, the API and SDK reference and the operator guides describe what main does today ([#20](../../../issues/20)). | none |
| qrdb-storage | planned | Moves the store onto go-qrdb as a client, with tenant DEKs and a barrier seal. Shelved. | none |

## Interfaces

- Web UI and HTTP management API, served by `cmd/webui`; [web-ui/](web-ui/), [api/api.md](api/api.md).
- Poller control API and Prometheus metrics endpoint, served by `cmd/go-netmon`; [api/api.md](api/api.md#poller-control-api).
- `netmon` CLI, a client of the management API (`cmd/netmon`); [cli/cli.md](cli/cli.md).
- Go client for the management API (`pkg/client`); [api/sdk.md](api/sdk.md).
- `mib-importer` tool (`cmd/mib-importer`) and `check-oid`, which prints one stored object (`cmd/check-oid`); [mibs/cli.md](mibs/cli.md).
- `netmon-backup` tool behind `make backup` and `make restore` (`cmd/netmon-backup`); [backup-restore/cli.md](backup-restore/cli.md).
- `make deploy` and `make migrate`; [deployment/cli.md](deployment/cli.md).

## Release criteria

- Every issue in the current milestone is closed or moved to a later one.
- CI is green on `main` for both the ordinary and the `fips` build.
- `make release-alpha`, `make release-candidate` and `make release` cut a release from `main` through the release workflow.
- TLS conforms to the handbook's TLS standard, 1.3 only (`tls13-only`).
- SPEC.md and ROADMAP.md agree feature for feature.
