### Changed

- **BREAKING** snmp-credentials: `/api/devices` no longer returns `community`, `auth_password` or `priv_password`; a device states `community_set`, `auth_password_set` and `priv_password_set` instead, and an update that omits a credential keeps the stored one. Upgrade the web UI and the `netmon` CLI together. ([#1](../../issues/1))
- **BREAKING** snmp-credentials: An update that changes the address or port of a device answers 400 unless it carries every credential the device uses. Enter the community or the SNMPv3 passwords again with the new address. ([#1](../../issues/1))
