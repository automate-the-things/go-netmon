# Testing

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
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
| `make coverage-report` | The same report, with no minimum | Go |
| `make vuln` | `govulncheck` alone | `govulncheck` |
| `make gosec` | The `gosec` linter alone, with the settings in `.golangci.yml` | golangci-lint |
| `make integration-test-mibs` | The MIB parser tests against the files in `mibs/`. `RUN=<pattern>` narrows them | Go |
| `make docker-run CMD="<command>"` | A command in the local `go-netmon:latest` image. Without `CMD`, the poller | Docker, `make docker-build` |
| `make toolchain-image` | Builds the integration-test image as `go-netmon-toolchain:latest` | Docker |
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
does.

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
`make integration-test-mibs` runs the MIB parser tests against the MIB files in
`mibs/`. It needs Go, not Docker. `RUN=<pattern>` is passed to `go test -run`.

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
