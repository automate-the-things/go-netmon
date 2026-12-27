### Fixed

- **snmp-polling**: Updating a device through the poller API no longer stops polling it when the update cannot be applied, for example because it names an unknown profile. The device keeps its old settings. ([#36](../../issues/36))
- **snmp-polling**: The poller finishes its shutdown when an SNMP connection fails to close, instead of leaving the reader of its results waiting. ([#36](../../issues/36))
- **snmp-polling**: A device removed while its first poll is starting, and then added again under the same name, is polled at its new address with its new credentials instead of the old ones. ([#36](../../issues/36))
- **snmp-polling**: A device with "timeout" in its name is no longer reported as unreachable when the poller fails to open its credentials. ([#36](../../issues/36))
