# Logging engineering

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

`internal/logging` builds the application's `*slog.Logger` from the `logging`
section of the configuration file. The settings are in the [user guide](user.md).

Some components still write with the standard `log` package. `SetDefault` sends
those lines through the configured logger at `WARN`, because the package has no
levels and a failure must survive `level: warn`. Progress lines are then at `WARN`
too, and `level: error` drops all of them. Examples:

- the OID learner's messages (`internal/metrics/oid_learner.go`)
- failed live-stream queries (`internal/webui/websocket/hub.go`)
- the two `DEBUG GetMIB` lines in `internal/webui/provider/provider.go`

## Use

```go
logger, closer, err := logging.New(cfg.Logging)
if err != nil {
    return fmt.Errorf("failed to initialize logging: %w", err)
}
logging.SetDefault(logger)
// ... run the service ...
closer.Close() // last; no-op for stdout
```

`main` owns the closer. `run` returns only when its background goroutines have
ended, `main` logs the outcome, and then the log file closes, so no line is
written to a closed file. In the web UI, `api.Server.Serve` ends the WebSocket
hub and the catalog refresh a MIB import starts before it returns.

Two exceptions can lose a line at the end of a shutdown:

- The web UI waits 5 seconds and the poller 10 seconds for running requests, and
  the web UI's 5 seconds also cover the hub and the refresh. Work that takes
  longer is left behind. The web UI logs a line that says so.
- The web UI does not wait for the read loop of an open WebSocket connection,
  which logs a malformed message or an abnormal close.

| Function | Purpose |
|---|---|
| `New(cfg)` | Logger and closer for the configured output |
| `NewWithWriter(cfg, w)` | The same logger over a caller-owned writer; tests use it to capture output |
| `SetDefault(logger)` | Makes the logger the process default, for `slog` and for the standard `log` package |
| `ParseLevel(name)` | The `slog.Level` for a configured name |
| `Discard()`, `OrDiscard(logger)` | A logger that drops every record, and the fallback to it for nil |

Components take the logger by injection and fall back to a discarding logger
when none is given. Code without an injected logger, such as the MIB loader, uses
the `slog` package functions:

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

## What a line leaves out

A line must never hold a community string, a passphrase, a request body or a response
body. An error can carry the body of an endpoint that refused a request, so the
exporter logs its write errors through `loggedError` and the web UI its poller
status errors through `loggedStatusError`. The error a caller gets keeps the body.

## Tests

`TestDebugTracingIsSilentAtInfo`, `TestStreamTracingIsSilentAtInfo` and
`TestWithLoggerGatesPollTracing` assert that `info` produces no output on these
paths and `debug` does.

`TestExporterLinesFollowTheLevel` and `TestDeviceStatusFailureLogLines` check the
level of a failure and that the response body stays out of its line.

`TestABadLoggingSettingStopsThePoller`,
`TestLoadConfigWarnsAndUsesTheDefaultsOnABadLoggingSetting` and
`TestRunServesWithABadLoggingSetting` cover a setting that does not load.

`TestThePollerLogsEveryLineAsJSON`, `TestTheWebUILogsEveryLineAsJSON` and the
tests beside them run each service as a process and read its log file: the
format, `level: warn`, the last line and a log file that cannot be opened.
`TestTheHubEndsBeforeTheLogFileCloses` ends the web UI during a live-stream query.

```bash
make test-logging
make coverage-logging
```
