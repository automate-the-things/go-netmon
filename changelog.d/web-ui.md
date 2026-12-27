### Fixed

- **web-ui**: Stopping the web UI lets the requests that are running complete, for up to 5 seconds, before its storage closes. Their responses were cut off before. ([#36](../../issues/36))
- **web-ui**: With no alarm firing, the bell says how many alarm rules could not be evaluated. It said that none could be, even when only some had failed. ([#36](../../issues/36))
