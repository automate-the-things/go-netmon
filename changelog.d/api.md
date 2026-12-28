### Fixed

- **api**: `POST /api/snmp/test` honours `timeout`: it limits the whole test, up to the server's 8 seconds, and a negative value answers `400`. It used to be ignored. ([#36](../../issues/36))
