# Testing

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-24
> Conflicts with this document are defects. Fix them here first.

How to run the test suites, how the integration stack works, and what a test here
must prove.

Contributor setup is in [CONTRIBUTING.md](../../CONTRIBUTING.md).

## Commands

| Target | Runs | Needs |
|---|---|---|
| `make test` | `go test -v -race -coverprofile=coverage.out ./...` | Go |
| `make vet-tags` | `go vet` with the `integration` build tag | Go |
| `make coverage` | The unit tests, failing when total coverage is below `COVERAGE_MIN` (82 percent) | Go |
| `make security` | `govulncheck`, then `trivy fs` for vulnerabilities and secrets | both tools on `PATH` |
| `make test-scripts`, `make lint-scripts` | The shell suites and `shellcheck` | `shellcheck` for the second |
| `make test-integration` (alias `make integration-test`) | The integration suite | Docker |
| `make e2e-up`, `make test-e2e` | The browser stack and the Playwright specs | Docker, Node, Chrome |
| `make test-e2e-guard` | The check that no browser spec targets production | none |
| `make test-toolchain`, `test-teardown`, `test-integration-harness`, `test-integration-guard`, `test-release` | Tests of the tooling, the integration harness and the release scripts | no Docker daemon |
| `make test-export-health` | Tests of the export-health measurement. Neither `ci-fast` nor CI runs it | none |
| `make ci-fast` | Formatting, vet, lint, the tooling, harness, release and guard tests, unit tests, build, MIB validation | Go, golangci-lint |
| `make ci` | `ci-fast` and the integration suite | Docker |

Unit tests sit beside the code as `*_test.go` and need no Docker. A file behind
`//go:build integration` is invisible to `make test`; `vet-tags` still checks it.
Code behind the `fips` tag is built and tested only by the FIPS jobs; see
[FIPS 140-3](../fips/engineering.md#ci).

## CI

`.github/workflows/ci.yml` has two tiers.

| Tier | When | Jobs |
|---|---|---|
| Pull request | Every pull request and merge-queue run | lint, security, unit tests, build, shell suites |
| Full | Push to `main`, manual run, or a pull request labelled `ci:full` | the same, plus FIPS and integration |

`CI Passed` is the gate over whichever tier ran. The security job runs
`make security`. CI does not run the browser specs, only their target guard.
`make ci` does not run `security`, `test-scripts` or `lint-scripts`, which CI
does. CI does not run `check-tracked` or `validate-mibs`.

## Integration suite

`make test-integration` runs `test/integration/run-tests.sh`. Pass a `-run`
pattern to the script directly:

```bash
test/integration/run-tests.sh TestEndToEnd
```

The script:

1. refuses a compose project that could be a deployed stack;
2. starts Prometheus and the SNMP simulator under a project name unique to the run;
3. tries to start a sibling Docker daemon. If the host cannot run a privileged
   container it prints a warning and the backup tests skip;
4. runs `go test -v -tags=integration` in the test container, over every package
   `test/integration/tagged-packages.sh` finds behind the `integration` tag;
5. removes its containers, volumes and networks on exit.

### Services

`docker-compose.test.yml` defines them.

| Service | Purpose |
|---|---|
| `prometheus` | Remote-write receiver. The version is set once, in `test/integration/Dockerfile.prometheus` |
| `snmp-simulator` | SNMP agent serving `test/integration/snmp-data/` |
| `dind` | Sibling Docker daemon for the backup tests, profile `dind` |
| `integration-test` | The test runner |
| `poller`, `webui`, `e2e-seed` | The browser stack, profile `e2e` |

The backup tests' helper image is built from the Go builder's own base image; it
is not pulled. The Prometheus, simulator and `docker:27-dind` base images are
pulled.

Host ports are ephemeral, so two stacks do not collide. To add a simulated
object, add an `OID|type|value` line to a `.snmprec` file.

### Manual stack

```bash
make integration-up      # start Prometheus and the simulator, print their ports
make integration-logs
make integration-shell   # a shell in the test container
make integration-down    # remove the stack and its volumes
```

The manual stack has one fixed project name, so one can exist per host.
Never remove a test stack with a bare `docker compose down -v`: without `-p` it
acts on the deployed stack. Use `make integration-down`.

`make integration-test-ordering` runs only the remote-write ordering tests.

## MIB parser tests

These tests parse the MIB files in `mibs/`. They carry the `integration` build
tag, so `make test` does not run them. They need Go and a checkout, not Docker
or a device.

| Command | Runs |
|---|---|
| `make integration-test-parser` | Every test in `internal/mib/parser`, with the `integration` tag |
| `make integration-test-parser-cisco-bgp` | The CISCO-BGP4-MIB test |
| `make integration-test-parser-critical` | The critical modules test |
| `make bench-parser-integration` | Every test, then the benchmarks |

To run one test:

```bash
go test -tags=integration ./internal/mib/parser/ -run TestIntegration_EnumValues -v
```

The tests search `standard`, `cisco`, `asr1001`, `vendor` and `r640` under
`mibs/`. A module that a test names and cannot find fails the test.

### What the parser tests check

`parser_integration_test.go`:

| Test (`TestIntegration_...`) | Fails when |
|---|---|
| `LoadAllASR1001MIBs` | A file in `mibs/asr1001` does not load, has no nodes, or loads under another module name |
| `ParseEveryASR1001Module` | Parsing a module in `mibs/asr1001` returns an error or panics |
| `CISCO_BGP4_MIB_NoEmptyOIDs`, `IF_MIB_NoEmptyOIDs`, `BGP4_MIB_NoEmptyOIDs` | An object has no numeric OID, or the module has fewer objects than its minimum |
| `TableStructureParsing` | IF-MIB does not have exactly five fully described tables |
| `OIDHierarchy` | An IF-MIB column is not linked to its row and table |
| `ObjectClassification` | IF-MIB has no scalar, table, entry, index or metric object, or an index column does not name its row |
| `PollableOIDValidation` | A pollable object has no valid numeric OID, or under 10 percent of a module's objects are pollable |
| `ChartabilityClassification` | A chartable IF-MIB object has no chart type, or an index column is chartable |
| `EnumValues` | The labels of `ifAdminStatus` or `ifOperStatus` are wrong |
| `CriticalMIBs` | One of the five critical modules does not resolve completely |
| `DetailedOIDDump` | One of the first 20 CISCO-BGP4-MIB objects, which it prints, has no numeric OID |

`parser_oid_integration_test.go`:

| Test (`TestIntegration_...`) | Fails when |
|---|---|
| `MIBParsing_NoEmptyOIDs` | IF-MIB, CISCO-BGP4-MIB or SNMPv2-MIB has an empty OID, a known OID is wrong, or an object does not survive storage |
| `StandardModulesParseCompletely` | SNMPv2-MIB, IF-MIB or IP-MIB loses objects, or a readable object has no type |

### Minimum object counts

| Module | Objects |
|---|---|
| IP-MIB | 293 |
| CISCO-PROCESS-MIB | 190 |
| CISCO-BGP4-MIB | 169 |
| IF-MIB | 91 |
| SNMPv2-MIB | 70 |
| BGP4-MIB | 57 |
| CISCO-MEMORY-POOL-MIB | 33 |

When a count drops below its minimum, find out which objects were lost before you
change the number.

## Browser specs

`tests/e2e/tests/` holds the Playwright specs for the web UI.

```bash
make e2e-up              # the stack above, a poller, a web UI and seed data
make test-e2e
make integration-down
```

| Variable | Default | Meaning |
|---|---|---|
| `NETMON_URL` | `http://localhost:8083` | The web UI under test |
| `NETMON_E2E_PORT` | `8083` | Host port `make e2e-up` publishes |
| `NETMON_DEVICE` | `snmpsim-01` | The device the specs open |
| `CHROME_PATH` | `/usr/bin/google-chrome` | The browser |

With another `NETMON_E2E_PORT`, set `NETMON_URL` to match.

`make test-e2e` runs `scripts/e2e-target-guard.sh`, which fails when a spec names a
disallowed address, then `npm ci`, then the specs. It does not start the stack.

## Rules

- **Mutate before you believe a test.** Remove the behavior the test claims to
  guard, run only that test, and require it to fail. A test that still passes is
  decoration. Mutate faithfully: an approximation of the old defect can pass a
  test the real defect would fail. Do it for each behavior independently.
- **A test whose outcome depends on a `select`, a goroutine finishing or an
  interleaving proves nothing until a mutation says otherwise.**
- **Do not let the fixture predetermine the answer.** Assert that the fixture
  reached the path (the call happened, the state exists, at least one element
  was measured). Pair a negative assertion with a positive one. A count
  assertion needs a non-zero count and a check on the content.
- **Make the fixture disagree with itself along every axis the rule reads**
  (row counts, parity, value counts). Fixed warm-up counts land on one phase of
  a cycle; iterate over the phases.
- **A fixture must be able to express the failing input.** If its type cannot
  represent a shape production accepts, no test built on it is evidence.
- **Do not reach the evidence through the code under test.** Do not assert
  against the constant or accessor the implementation uses; spell the expected
  value out or read the underlying state.
- **Name the outcome, not the mechanism**, and never lock a defect in as the
  expected behavior.
- **A bound is tested only by a case that would exceed it**, with a ceiling well
  below the unbounded behavior. Release blocked handlers before closing a test
  server.
- **Do not measure process-global counters as before/after deltas.** Give the
  code under test its own counters.
- **A mock is a claim about the server.** Ask the URL the product asks, decode
  into a raw map to tell an absent field from an empty one, and render the page
  once against a real server.
- **Flaky tests are evidence.** Reproduce a timing failure with the single test
  in a loop (`-count=20`), not the suite. Before widening a margin, ask what the
  failure would mean if it were not a coincidence. A race test must be able to
  reach the race: raise contention, and park the other party so the violating
  state persists while you look at it.
- **A tolerance is a claim.** Say what the number means and keep it below the
  smallest defect it must catch.

## Test plan

What proves each feature in [SPEC.md](../SPEC.md), and which tests are missing.

### Levels

| Level | Runs | Use it for |
|---|---|---|
| Unit | Every pull request | Any behavior that a loopback agent or a fake server can show |
| Shell | Every pull request | Scripts, make targets and workflow files |
| FIPS | `main`, or a pull request labelled `ci:full` | Behavior that differs in the `fips` build |
| Integration | `main`, or a pull request labelled `ci:full` | Behavior of a real Prometheus or a real Docker daemon |
| Browser | By hand: `make e2e-up`, `make test-e2e` | What a user sees and does on a page |

Use the lowest level that can fail for the right reason.

### What needs more than a unit test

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

### Missing tests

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

### Work that brings its own tests

| Work | Issue |
|---|---|
| One sender for all metrics | [#2](../../../../issues/2) |
| Bounded, cached metric reads | [#3](../../../../issues/3) |
| FIPS policy and authPriv polling | [#4](../../../../issues/4) |
| SBOM contents and licence checks | [#15](../../../../issues/15) |
| SNMP credential handling | [#1](../../../../issues/1) |
