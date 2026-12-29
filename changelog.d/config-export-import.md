### Fixed

- **config-export-import**: An import keeps the stored SNMPv3 credentials of a device that is already on the instance and stays on SNMPv3, instead of erasing them. ([#39](../../issues/39))
- **config-export-import**: A device renamed or deleted while an import is being applied is no longer polled again under its old name. ([#36](../../issues/36))
- **config-export-import**: A device imported under a name that a rename could not remove from the poller is polled at its new address, not at the renamed device's. ([#36](../../issues/36))
- **config-export-import**: An import stores an SNMP version such as `V2C` in lower case and without spaces, so the poller no longer refuses the device. ([#39](../../issues/39))
- **config-export-import**: The Go client keeps the `enabled` state of a device when a program exports the configuration with `ExportConfig` and imports it with `ImportConfig`. ([#36](../../issues/36))
