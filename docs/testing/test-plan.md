# Test plan

> **Status: REFERENCE** · Scope: go-netmon · Last verified: 2026-12-23

What proves each feature in [SPEC.md](../SPEC.md), and which tests are missing.
How to run the suites and the rules a test must meet are in
[engineering.md](engineering.md).

## Levels

| Level | Runs | Use it for |
|---|---|---|
| Unit | Every pull request | Any behavior that a loopback agent or a fake server can show |
| Shell | Every pull request | Scripts, make targets and workflow files |
| FIPS | `main`, or a pull request labelled `ci:full` | Behavior that differs in the `fips` build |
| Integration | `main`, or a pull request labelled `ci:full` | Behavior of a real Prometheus or a real Docker daemon |
| Browser | By hand: `make e2e-up`, `make test-e2e` | What a user sees and does on a page |

Use the lowest level that can fail for the right reason.

## What needs more than a unit test

| Behavior | Level | Test |
|---|---|---|
| Samples travel from a device to Prometheus | Integration | `integration_test.go` |
| Prometheus refuses or drops out-of-order samples as expected | Integration | `ordering_test.go` |
| A volume keeps its files and owners through backup and restore | Integration | `backup_test.go` |
| MD5, SHA-1 and DES are refused | FIPS | `internal/snmp/v3_fips_test.go` |
| A FIPS build has no live stream | FIPS | `internal/webui/api/websocket_fips_test.go` |
| Each tab subscribes only to what it shows | Browser | `lazy-subscribe.spec.ts` |
| Selecting a table row filters its charts | Browser | `row-table.spec.ts` |
| Attestations and multi-architecture images | Release workflow | none outside a release |

Run the browser specs before merging a change to the web pages.

## Missing tests

Highest risk first.

| Feature | Level | The test must show |
|---|---|---|
| deployment | Shell | `migrate.sh` refuses a non-empty destination without `--replace`, keeps the old data, and restarts services after a failed copy |
| deployment | Shell | `deploy.sh` fails when a unit is down or does not answer |
| snmp-walk | Unit | A walk stops at its limit, says so, and names objects; SNMPv1 is walked without GETBULK |
| testing | Shell | CI fails when the backup tests cannot reach a Docker daemon |
| testing | Shell | Tests and deployments use one Prometheus major version |
| snmp-polling | Unit | A silent device does not delay another; each device keeps its own interval; the longest wait is 15 minutes; an SNMPv1 device is polled |
| devices | Unit | A renamed device is polled under its new name only |
| logging | Unit | A bad setting stops the poller; the web UI warns and uses defaults |
| deployment | Unit | The web UI reports ready only after its port accepts connections |
| api | Unit | Only the SNMP test and walk send a packet to a device |
| alarms | Unit | The API and the alarm bell report rules that could not be evaluated |
| cli | Unit | Every client method reaches a real route |
| web-ui | Browser | Profiles can be listed, created and deleted |
| snmp-polling | Integration | SNMPv1 and SNMPv3 devices reach Prometheus |
| release | Unit | The poller and the web UI report their version |
| dashboard-generation | Unit | A generated Grafana file queries its module's metrics |
| startup-sync | Unit | An SNMPv1 device is read at start |
| docs, ci | Shell | Every page has a banner and is indexed; no job prunes Docker |

## Tests already planned

| Work | Tests listed in |
|---|---|
| One sender for all metrics | [plans/2.md](../plans/2.md) |
| Bounded, cached metric reads | [plans/3.md](../plans/3.md) |
| FIPS policy and authPriv polling | [plans/4.md](../plans/4.md) |
| SBOM contents and licence checks | [plans/15.md](../plans/15.md) |
| SNMP credential handling | [#1](../../../../issues/1) |
