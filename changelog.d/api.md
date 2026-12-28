### Fixed

- **api**: A `404` now means that the device, MIB, profile or assignment is not stored. A read that fails in the store answers `500` instead of `404`, and an update, delete or assignment that names an unknown record answers `404` instead of `500`. ([#36](../../issues/36))
- **api**: `POST /api/snmp/test` honours `timeout`: it limits the whole test, up to the server's 8 seconds, and a negative value answers `400`. It used to be ignored. ([#36](../../issues/36))
