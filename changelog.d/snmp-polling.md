### Changed

- **snmp-polling**: An SNMPv3 device whose engine ID is not 5 to 32 bytes long, the length RFC 3411 requires, is refused and its polls fail. Give such a device a valid engine ID. ([#40](../../issues/40))
- **snmp-polling**: A response in which a string declares one byte more than it carries, as some MikroTik devices send, is now read instead of failing the request. ([#40](../../issues/40))
- **snmp-polling**: An empty object identifier value in a response is now read as `.0.0` instead of failing the request. ([#40](../../issues/40))

### Security

- **snmp-polling**: gosnmp is raised to v1.47.0, which fixes [GHSA-w96x-5v55-24xx](https://github.com/gosnmp/gosnmp/security/advisories/GHSA-w96x-5v55-24xx) (critical): an attacker able to answer in place of an SNMPv3 device could have forged, unauthenticated responses accepted as authenticated ones. ([#40](../../issues/40))
