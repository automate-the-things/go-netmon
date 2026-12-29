# Integration tests

> **Status: REFERENCE** · Last verified: 2026-12-27
> What is in this directory. How to run it is in [docs/testing/engineering.md](../../docs/testing/engineering.md).

| Path | What it is |
|---|---|
| `run-tests.sh` | Runs the suite in its own compose project and removes it after |
| `stack.sh` | The manual and browser stacks behind `make integration-up`, `-down`, `-logs`, `-shell` and `make e2e-up` |
| `tagged-packages.sh` | Lists the packages holding `integration`-tagged tests |
| `clean.sh` | Removes the stacks that killed runs left behind. `make -C test/integration clean` runs it |
| `Makefile` | Targets that run one group of tests, such as `make -C test/integration test-snmp` |
| `compose-guard.sh` | Refuses a compose project that could be a deployed stack |
| `harness-tests.sh`, `teardown-tests.sh`, `guard-tests.sh` | Tests of the harness itself. No Docker daemon needed |
| `Dockerfile.*` | The Prometheus, simulator, helper and test-runner images |
| `prometheus.yml` | The configuration built into the Prometheus image |
| `snmp-data/` | Simulated devices, one `.snmprec` file per community, and the browser stack's seed document |
| `e2e-seed.sh` | Imports that seed document into the browser stack's web UI |
| `integration_test.go` | Poll the simulator, export to Prometheus, query it back |
| `ordering_test.go` | How the exporter behaves when the receiver refuses out-of-order samples |
| `endpoint_cost_test.go` | Counts each endpoint's Prometheus queries and compares them with the audit in `docs/api/engineering.md` |
| `backup_test.go` | Volume round trips against a sibling Docker daemon. Without one they fail under `run-tests.sh`, and skip under a plain `go test` |
| `table_index_test.go` | Table index extraction, and the poll-to-remote-write pipeline against an in-process agent. No build tag, so `make test` runs it too |

## Adding a test

1. Start the file with `//go:build integration`.
2. Read service addresses from `PROMETHEUS_URL`, `SNMP_HOST` and `SNMP_PORT`.
3. Add simulated objects to `snmp-data/public.snmprec`. A new `.snmprec` file also
   needs a `COPY` line in `Dockerfile.snmpsim`.

A tagged file in any package is found and run; nothing needs registering.
