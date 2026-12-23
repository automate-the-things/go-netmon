# Integration tests

> **Status: REFERENCE** · Last verified: 2026-12-23
> What is in this directory. How to run it is in [docs/testing/engineering.md](../../docs/testing/engineering.md).

| Path | What it is |
|---|---|
| `run-tests.sh` | Runs the suite in its own compose project and removes it after |
| `stack.sh` | The manual and browser stacks behind `make integration-*` and `make e2e-up` |
| `tagged-packages.sh` | Lists the packages holding `integration`-tagged tests |
| `compose-guard.sh` | Refuses a compose project that could be a deployed stack |
| `harness-tests.sh`, `teardown-tests.sh`, `guard-tests.sh` | Tests of the harness itself. No Docker daemon needed |
| `Dockerfile.*` | The Prometheus, simulator, helper and test-runner images |
| `snmp-data/` | Simulated devices, one `.snmprec` file per community, and the browser stack's seed |
| `integration_test.go` | Poll the simulator, export to Prometheus, query it back |
| `ordering_test.go` | How the exporter behaves when the receiver refuses out-of-order samples |
| `backup_test.go` | Volume round trips against a sibling Docker daemon; skipped without one |
| `table_index_test.go` | Table index extraction. No build tag, so `make test` runs it |

## Adding a test

1. Start the file with `//go:build integration`.
2. Read service addresses from `PROMETHEUS_URL`, `SNMP_HOST` and `SNMP_PORT`.
3. Add simulated objects to `snmp-data/public.snmprec`.

A tagged file in any package is found and run; nothing needs registering.
