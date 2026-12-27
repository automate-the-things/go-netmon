### Fixed

- **config-export-import**: An import keeps the stored SNMPv3 credentials of a device that is already on the instance and stays on SNMPv3, instead of erasing them. ([#39](../../issues/39))
- **config-export-import**: An import stores an SNMP version such as `V2C` in lower case and without spaces, so the poller no longer refuses the device. ([#39](../../issues/39))
- **config-export-import**: The Go client keeps the `enabled` state of a device when a program exports the configuration with `ExportConfig` and imports it with `ImportConfig`. ([#36](../../issues/36))
- **config-export-import**: `netmon config export --output FILE` always leaves a regular file at mode 0600, also when the file existed with another mode. A failed write keeps the old file. ([#36](../../issues/36))
