### Fixed

- **web-ui**: Stopping the web UI lets the requests that are running complete, for up to 5 seconds, before its storage closes. Their responses were cut off before. ([#36](../../issues/36))
