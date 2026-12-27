### Fixed

- **snmp-polling**: Updating a device through the poller API no longer stops polling it when the update cannot be applied, for example because it names an unknown profile. The device keeps its old settings. ([#36](../../issues/36))
