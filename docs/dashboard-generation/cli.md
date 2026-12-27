# `mib-importer dashboard`

> **Status: NORMATIVE** · Scope: `cmd/mib-importer` dashboard commands · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

Generates Grafana dashboard files from the MIB store. The other `mib-importer`
commands are in [MIB importer](../mibs/cli.md).

The store admits one process. While the poller runs, its store cannot be opened.
Use the poller's endpoint instead:

```bash
curl -X POST http://localhost:9080/api/dashboards/generate
```

Put options before the module name. An option after it is ignored.

## Exit status

| Status | Meaning |
| --- | --- |
| 0 | Done |
| 1 | The command failed. For `generate-all`, also when any module failed or any file could not be written; the others are kept. |
| 2 | An unknown or malformed option |

## generate

```
mib-importer dashboard generate [options] <module>
```

| Option | Type | Default | Meaning |
| --- | --- | --- | --- |
| `--storage-path` | path | `/app/data/mib-storage` | MIB store |
| `--output-dir` | path | `./grafana/provisioning/dashboards/_generated` | Where to write |
| `--overwrite` | bool | `false` | Replace an existing file |
| `--validate` | bool | `true` | Check the dashboard before writing |
| `--prometheus-url` | URL | see below | Prometheus to filter by |

`<module>` is required. The file is `<module>.json`, with the name as it is in the
store. The poller's endpoint writes `IF-MIB` as `if-mib.json` instead. The command fails when the
module is not in the store, has no pollable objects, has no series in a reachable
Prometheus, or already has a file and `--overwrite` is not set.

```bash
mib-importer dashboard generate --storage-path data/mib-storage --overwrite IF-MIB
```

## generate-all

```
mib-importer dashboard generate-all [options]
```

Takes the options of `generate`, and:

| Option | Type | Default | Meaning |
| --- | --- | --- | --- |
| `--index` | bool | `true` | Write `index.json`, a list of the dashboards that have a file |

- `--overwrite` first deletes every `*.json` in the output directory except
  `index.json`. Do not point it at a directory with your own dashboards.
- Without `--overwrite`, a module that has a file is skipped.
- A module with nothing to show is left out and named in the output. It does not
  change the exit status.
- `index.json` is written only when the run wrote at least one dashboard. A failure
  to write it is a warning.
- The command fails when no module gives a dashboard.

```bash
mib-importer dashboard generate-all --storage-path data/mib-storage --overwrite
```

## list

```
mib-importer dashboard list [options]
```

| Option | Type | Default | Meaning |
| --- | --- | --- | --- |
| `--storage-path` | path | `/app/data/mib-storage` | MIB store |
| `--pollable` | bool | `false` | Show each module's pollable object count |
| `--verbose` | bool | `false` | Show description, object count and load time |
| `--prometheus-url` | URL | see below | Accepted, with no effect on the list |

```bash
mib-importer dashboard list --storage-path data/mib-storage --pollable
```

## clean

```
mib-importer dashboard clean [options]
```

| Option | Type | Default | Meaning |
| --- | --- | --- | --- |
| `--output-dir` | path | `./grafana/provisioning/dashboards/_generated` | Directory to clean |
| `--force` | bool | `false` | Do not ask first |

Lists the `*.json` files, asks, and removes them. `index.json` stays. Any answer but
`y` cancels, with status 0. Without a terminal, use `--force`.

```bash
mib-importer dashboard clean --output-dir ./dashboards --force
```

## help

`mib-importer dashboard help` prints the usage. A missing or unknown subcommand
prints it too, with status 1.

```bash
mib-importer dashboard help
```

## Prometheus URL

The first one set wins:

1. `--prometheus-url`
2. `NETMON_DASHBOARD_PROMETHEUS_URL`
3. `dashboard.prometheus_url` in the configuration file
4. `http://prometheus:9090`

When it cannot be reached, the command warns and does not filter.
