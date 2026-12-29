### Changed

- **snmp-polling**: An SNMPv3 device whose engine ID is not 5 to 32 bytes long, the length RFC 3411 requires, is refused and its polls fail. Give such a device a valid engine ID. ([#40](../../issues/40))
- **snmp-polling**: A response in which a string declares one byte more than it carries, as some MikroTik devices send, is now read instead of failing the request. ([#40](../../issues/40))
- **snmp-polling**: An empty object identifier value in a response is now read as `.0.0` instead of failing the request. ([#40](../../issues/40))

### Fixed

- **snmp-polling**: Updating a device through the poller API no longer stops polling it when the update cannot be applied, for example because it names an unknown profile. The device keeps its old settings. ([#36](../../issues/36))
- **snmp-polling**: The poller finishes its shutdown when an SNMP connection fails to close, instead of leaving the reader of its results waiting. ([#36](../../issues/36))
- **snmp-polling**: A device removed while its first poll is starting, and then added again under the same name, is polled at its new address with its new credentials instead of the old ones. ([#36](../../issues/36))
- **snmp-polling**: A device with "timeout" in its name is no longer reported as unreachable when the poller fails to open its credentials. ([#36](../../issues/36))
- **snmp-polling**: A device that the network cannot reach, for example with `no route to host`, is now reported as unreachable and polled less often. It was reported as a failed poll and polled at its normal interval. ([#36](../../issues/36))
- **snmp-polling**: A device that answers a GET with `tooBig` and then stops answering the smaller requests is no longer reported as unreachable in that poll. ([#36](../../issues/36))

### Security

- **snmp-polling**: gosnmp is raised to v1.47.0, which fixes [GHSA-w96x-5v55-24xx](https://github.com/gosnmp/gosnmp/security/advisories/GHSA-w96x-5v55-24xx) (critical): an attacker able to answer in place of an SNMPv3 device could have forged, unauthenticated responses accepted as authenticated ones. ([#40](../../issues/40))
