### Fixed

- **metrics**: `scripts/measure-export-health.sh edit` now fails when the API refuses or never receives the edit, and judges a counter that had no baseline as if it had started at 0. It used to report success in both cases. ([#36](../../issues/36))
- **metrics**: The metric catalog and device samples no longer reach the remote-write endpoint at the same time: one sender writes both, in turn. A catalog row the endpoint would refuse as out of order no longer costs the rest of the catalog. ([#2](../../issues/2))
- **metrics**: `gonetmon_export_stalled` now reports 1 when no write to the remote-write endpoint has ever succeeded. Each new sample used to restart the count, so the alarm `MetricsNotReachingPrometheus` could not fire for an endpoint that was down from the start. ([#2](../../issues/2))
- **metrics**: `/api/oid-learner/tables` no longer reads a learned table while a poll is changing it. ([#36](../../issues/36))
- **metrics**: A table index of the type `InetAddressIPv4` or `InetAddressIPv6` now gives a label with the whole address, and the index columns after it keep their own values. The first number of the address used to be read as a length or an address family. ([#36](../../issues/36))
- **metrics**: A table index declared as an `InetAddress` of exactly 4 or 16 octets now gives a label with the whole address, and one of the type `InetAddressIPv4z` or `InetAddressIPv6z` gives the address, `%` and the zone number. The index columns after them keep their own values. ([#36](../../issues/36))
- **metrics**: The metric catalog now lists an object of the type `InetAddressIPv4`, `InetAddressIPv6`, `InetAddressIPv4z` or `InetAddressIPv6z` with the kind `string`. It used to be listed as a gauge. ([#36](../../issues/36))
