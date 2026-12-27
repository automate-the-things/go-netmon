### Fixed

- **snmp-polling**: Updating a device through the poller API no longer stops polling it when the update cannot be applied, for example because it names an unknown profile. The device keeps its old settings. ([#36](../../issues/36))
- **snmp-polling**: The poller finishes its shutdown when an SNMP connection fails to close, instead of leaving the reader of its results waiting. ([#36](../../issues/36))
