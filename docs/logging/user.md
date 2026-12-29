# Logging

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

The poller and the web UI read the `logging` section of the configuration file at
start. `CONFIG_PATH` names the file; without it, it is `config.yaml` in the working
directory. Restart a service to apply a change.

## Configure

```yaml
logging:
  level: "info"    # debug | info | warn | error
  format: "json"   # json | text
  output: "stdout" # stdout | file
  file: ""         # required when output is "file"
```

| Key | Default | Meaning |
|---|---|---|
| `level` | `info` | Lowest severity kept |
| `format` | `json` | `json` for a log collector, `text` for a terminal |
| `output` | `stdout` | `stdout`, or `file` to append to the path in `file` |
| `file` | none | Log file path. Required when `output` is `file`. A new file is created with mode 0640 |

With a value that is not listed, or with `output: file` and no `file`, the
configuration does not load:

- The poller stops with an error.
- The web UI prints `Warning: failed to load config, using defaults` and runs with
  the defaults, not with the rest of the file. Addresses given as flags or
  environment variables still apply.

With a log file that cannot be opened:

- The poller stops with an error.
- The web UI prints `Warning: failed to initialize logging, using the default
  logging settings` on standard error, and serves with the defaults in the table
  above. The rest of the configuration still applies.

The file is not rotated. Under the supplied systemd units, the service can write
only below `/var/lib/go-netmon`.

## Find out why a device or a graph has no data

Set `level: "debug"` and restart the service.

| Service | What `debug` adds |
|---|---|
| Poller | How each OID is classified (scalar, table, organizational node), the scalar requests sent, the number of results for each, dropped results, and a line for each successful poll |
| Web UI, API | The queries sent to Prometheus, how label values are resolved, and the size and first entry of each result |
| Web UI, live stream | Each streaming round, up to three sample metrics per query, client connections and dropped frames |

The poller writes a line per OID per poll at this level. Return to `info` when
you are done.

## Output that ignores these settings

Lines written before the configuration is read are plain text on standard error:
the version, the web UI's storage paths, and an error or a warning about the
configuration or the log file. Capture the service's standard error to keep them.

Some components do not set a level yet. Their lines follow `format` and `output`,
but all of them are logged as `WARN`, progress included, and `level: "error"`
drops them all, failures included. Examples are the poller's `[OID LEARNER]`
lines, failed live-stream queries and the web UI's `DEBUG GetMIB` lines.
