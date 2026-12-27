# Logging engineering

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

`internal/logging` builds the application's `*slog.Logger` from the `logging`
section of the configuration file. The settings are in the [user guide](user.md).

Not all output obeys the section. Some components write with the standard `log`
package, and those lines appear at every level, on standard error. Examples:

- the exporter's flush messages (`internal/metrics/prometheus.go`)
- a line for each poll's result (`cmd/go-netmon/main.go`)
- failed live-stream queries (`internal/webui/websocket/hub.go`)
- the two `DEBUG GetMIB` lines in `internal/webui/provider/provider.go`

## Use

```go
logger, closer, err := logging.New(cfg.Logging)
if err != nil {
    return fmt.Errorf("failed to initialize logging: %w", err)
}
defer closer.Close() // no-op for stdout
```

| Function | Purpose |
|---|---|
| `New(cfg)` | Logger and closer for the configured output |
| `NewWithWriter(cfg, w)` | The same logger over a caller-owned writer; tests use it to capture output |
| `ParseLevel(name)` | The `slog.Level` for a configured name |
| `Discard()`, `OrDiscard(logger)` | A logger that drops every record, and the fallback to it for nil |

Components take the logger by injection and fall back to a discarding logger
when none is given:

```go
server, err := api.NewServer(api.Config{ /* ... */ Logger: logger})
poll := poller.NewWithExporter(cfg, mibLoader, exporter, poller.WithLogger(logger))
```

## Errors

`config.Config.Validate` checks all four settings when the file loads. `New`
checks them again and returns:

| Error | Cause |
|---|---|
| `*LevelError`, `*FormatError`, `*OutputError` | An unsupported value |
| `*FilePathError` | `output` is `file` and `file` is empty |
| `*FileOpenError` | The log file cannot be opened. It wraps the cause |

## Cost when the level is off

Two techniques, chosen per site:

- **Structured attributes.** `logger.DebugContext(ctx, "msg", "labels", m)`
  hands `slog` the value; nothing is formatted unless a handler keeps the
  record. This is used wherever the arguments are already in hand.
- **An explicit `Enabled` check.** Where the *call site itself* is expensive
  (a loop over every OID on a device, a loop over every metric in a query
  result, slicing a sample, or building a key list) the block is guarded
  with `logger.Enabled(ctx, slog.LevelDebug)`. Structured attributes would not
  help there, because the loop runs before `slog` is ever reached.

## Tests

`TestDebugTracingIsSilentAtInfo`, `TestStreamTracingIsSilentAtInfo` and
`TestWithLoggerGatesPollTracing` assert that `info` produces no output on these
paths and `debug` does.

`TestABadLoggingSettingStopsThePoller`,
`TestLoadConfigWarnsAndUsesTheDefaultsOnABadLoggingSetting` and
`TestRunServesWithABadLoggingSetting` cover a setting that does not load.

```bash
make test-logging
make coverage-logging
```
