### Fixed

- **snmp-walk**: A walk that runs out of time while it connects to the device now answers `504` with `timed_out: true`, as a connection test does. It answered `502`, a failed connect. ([#36](../../issues/36))
- **snmp-walk**: A walk may take up to 50 seconds and then answers that the device timed out. A walk longer than 15 seconds used to lose its connection and return nothing. ([#36](../../issues/36))
