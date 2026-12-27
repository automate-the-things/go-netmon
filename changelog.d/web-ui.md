### Fixed

- **web-ui**: Adding a MIB to a profile, removing one, or deleting a profile now reaches the poller for every device on the profile. Those devices used to keep polling the old set until something else changed them. ([#36](../../issues/36))
- **web-ui**: `GET /api/mibs/{id}/tables` lists tables and columns in OID order. The order used to be random, so a limited list could show different tables on each call. ([#36](../../issues/36))
