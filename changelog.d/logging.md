### Changed

- **logging**: The line for each successful poll is now logged at `debug`. Set `level: "debug"` to see it. ([#36](../../issues/36))
- **logging**: The lines for each metrics flush, metrics query and poller configuration request are now logged at `debug`. A metrics write that will be retried is a `warn`, and one that loses samples is an `error`. The wording of these lines changed: update log searches that match the old text. ([#36](../../issues/36))
- **logging**: The line for a refused metrics write or a failed device status request no longer includes the response body. ([#36](../../issues/36))

### Fixed

- **logging**: Startup, shutdown, polling and MIB loading messages of both services now follow the `level`, `format` and `output` settings instead of always being plain text on standard error. ([#36](../../issues/36))
- **logging**: The web UI starts with the default logging settings, and prints a warning, when its log file cannot be opened. ([#36](../../issues/36))
- **logging**: The web UI no longer loses the last log lines of its live stream when it stops. ([#36](../../issues/36))
- **logging**: Metrics export failures that lose samples and web UI API requests that fail are no longer dropped at `level: "error"`. ([#36](../../issues/36))
