### Fixed

- **metrics**: `scripts/measure-export-health.sh edit` now fails when the API refuses or never receives the edit, and judges a counter that had no baseline as if it had started at 0. It used to report success in both cases. ([#36](../../issues/36))
- **metrics**: The metric catalog and device samples no longer reach the remote-write endpoint at the same time: one sender writes both, in turn. A catalog row the endpoint would refuse as out of order no longer costs the rest of the catalog. ([#2](../../issues/2))
- **metrics**: `gonetmon_export_stalled` now reports 1 when no write to the remote-write endpoint has ever succeeded. Each new sample used to restart the count, so the alarm `MetricsNotReachingPrometheus` could not fire for an endpoint that was down from the start. ([#2](../../issues/2))
