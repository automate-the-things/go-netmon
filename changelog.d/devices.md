### Fixed

- **devices**: Renaming a device stops the poller polling it under its old name. The old name used to be polled until the poller restarted. ([#36](../../issues/36))
- **devices**: A device, profile or MIB whose stored record cannot be read is reported with the read error when it is updated or deleted, instead of as "not found". `GET /api/devices/{id}` answers 500 for it instead of 404. ([#36](../../issues/36))
- **devices**: Deleting a device removes it with all its assignments or, when it fails, removes nothing. A failed delete can be repeated. ([#36](../../issues/36))
- **devices**: Creating or updating a device stores an SNMP version such as `V2C` in lower case and without spaces, so the poller no longer refuses the device. A version other than `1`, `2c`, `3`, `v1`, `v2c` or `v3` is answered with 400 instead of being stored and never polled. ([#36](../../issues/36))
- **devices**: The configuration the poller reads at start carries the SNMP version in the form it accepts, also for a device stored earlier as, for example, `V2C`. ([#36](../../issues/36))
- **devices**: Device names with special characters now reach the poller unchanged. ([#36](../../issues/36))
