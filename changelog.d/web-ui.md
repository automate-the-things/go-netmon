### Fixed

- **web-ui**: `GET /api/mibs/{name}` reports which objects are pollable, with their access, status, enumeration labels and table position. It said `pollable: false` for every object. ([#36](../../issues/36))
- **web-ui**: Closing a dashboard no longer makes another open one miss a live update or get it twice. ([#36](../../issues/36))
- **web-ui**: A device, MIB or profile record that cannot be decoded is still left out of its list, and the log now has a warning with its key. ([#36](../../issues/36))
- **web-ui**: Deleting a MIB or a profile now removes all of it or nothing. A failure part way used to leave some of its name and assignments behind. ([#36](../../issues/36))
- **web-ui**: Dashboards get their panel names and units back as soon as Prometheus answers. When the first read of the metric catalog failed, they stayed without them for up to 5 minutes. ([#36](../../issues/36))
- **web-ui**: The web UI store now frees its block cache when it is closed and when opening it fails. ([#36](../../issues/36))
- **web-ui**: Deleting a MIB or a profile now fails, and deletes nothing, when its assignments cannot be read. It used to report success and could leave them behind. ([#36](../../issues/36))
- **web-ui**: Listing a device's MIBs now fails when its assignments cannot be read, instead of returning a shorter list. ([#36](../../issues/36))
- **web-ui**: Stopping the web UI lets the requests that are running complete, for up to 5 seconds, before its storage closes. Their responses were cut off before. ([#36](../../issues/36))
- **web-ui**: With no alarm firing, the bell says how many alarm rules could not be evaluated. It said that none could be, even when only some had failed. ([#36](../../issues/36))
- **web-ui**: Adding a MIB to a profile, removing one, or deleting a profile now reaches the poller for every device on the profile. Those devices used to keep polling the old set until something else changed them. ([#36](../../issues/36))
- **web-ui**: `GET /api/mibs/{id}/tables` lists tables and columns in OID order. The order used to be random, so a limited list could show different tables on each call. ([#36](../../issues/36))
