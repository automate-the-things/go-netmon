# Endpoint audit

> **Status: REFERENCE** · Scope: go-netmon · Last verified: 2026-12-27

Where each HTTP endpoint gets its answer, and what one request costs. The
endpoints themselves are described in [api.md](api.md).

## How to read the tables

| Class | Meaning |
|---|---|
| state | The answer is held by the web UI or by the poller, and a poll or a [collector](#collectors) updates it |
| live: prometheus | The request queries Prometheus |
| live: snmp | The request contacts the device |
| live: storage | The request reads or writes the web UI's record store or the MIB files. It may also tell the poller of a change |

A request that uses more than one source has the class of the most costly one it
needs for its reply. Reading a state the poller holds takes one HTTP call to the
poller, and no device is contacted.

| Column | Meaning |
|---|---|
| Prometheus | Queries sent to Prometheus for one request |
| Poller | HTTP calls to the poller's [control API](#poller-control-api-routes) for one request |
| SNMP | Datagrams sent to the device for one request |
| Cost driver | What the cost grows with |
| Measured | Response bodies received from Prometheus and from the poller, datagrams received by the device, and the body of the reply |
| Callers | Functions of the browser UI (`internal/webui/static/js/app.js`) and of the Go client (`pkg/client`) that call the endpoint |

The counts are for a request that succeeds. The poller client sends a call again
when the poller answers with a 5xx status or not at all, so a failing poller is
called more often.

**The fixture.** One device, `core-01`, with one module of two tables. Each table
has four columns and 125 rows, so the device has 1,000 series. The web UI has the
real record store and MIB loader, and an SNMP agent answers for the device.
Prometheus and the poller are stand-ins that count requests and bytes.
1 kB is 1,000 bytes, uncompressed.

**The command.** `make test-webui-api` runs three tests in
`internal/webui/api/endpoint_audit_test.go`:

| Test | Fails when |
|---|---|
| `TestEveryRouteIsAudited` | A route is registered without a row below, or a row has no route |
| `TestARouteMakesTheRequestsItsAuditStates` | A request makes other calls than its row states. It also logs the figures of the Measured column |
| `TestOnlyTheSNMPRoutesContactADevice` | A route of another class than `live: snmp` contacts the device |

The tests check the counts, not the sizes. A size changes with the fixture.

## Management API routes

### Devices

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `GET /api/devices` | live: storage | 0 | 0 | 0 | devices stored | reply 0.2 kB | `app.js`: `loadStoredDevices`, `loadDevices`; client: `ListDevices`, `Health` |
| `POST /api/devices` | live: storage | 0 | 1 | 0 | one poller call | poller < 0.1 kB, reply 0.2 kB | `app.js`: `saveDevice`; client: `CreateDevice` |
| `GET /api/devices/{id}` | live: storage | 0 | 0 | 0 | one record | reply 0.2 kB | `app.js`: `showDeviceDetails`, `showEditDeviceModal`; client: `GetDevice` |
| `PUT /api/devices/{id}` | live: storage | 0 | 1 | 0 | one poller call | poller < 0.1 kB, reply 0.2 kB | `app.js`: `saveDevice`; client: `UpdateDevice` |
| `DELETE /api/devices/{id}` | live: storage | 0 | 1 | 0 | one poller call | poller < 0.1 kB, reply empty | `app.js`: `deleteDevice`; client: `DeleteDevice` |

### Device status

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `GET /api/devices/{id}/status` | state | 0 | 1 | 0 | one poller call | poller 0.2 kB, reply 0.2 kB | `app.js`: `fetchAndDisplayDeviceStatus`; client: `DeviceStatus` |
| `GET /api/devices/status` | state | 0 | 1 | 0 | one poller call whatever the number of devices; the poller's reply grows with it | poller 0.3 kB, reply 0.4 kB | `app.js`: `fetchFleetPage` |
| `GET /api/devices/status/{name}` | state | 0 | 1 | 0 | one poller call | poller 0.2 kB, reply 0.2 kB | none |

### SNMP test and walk

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `POST /api/devices/{id}/test-snmp` | live: snmp | 0 | 0 | ≥ 1 | one GET; the device's timeout and retries | 1 datagram, reply 0.8 kB | `app.js`: `testSNMPConnection`; client: `TestDeviceSNMP` |
| `POST /api/snmp/test` | live: snmp | 0 | 0 | ≥ 1 | one GET; the device's timeout and retries | 1 datagram, reply 0.8 kB | client: `TestSNMP` |
| `GET /api/devices/{id}/walk` | live: snmp | 0 | 0 | ≥ 1 | objects under the walked OID, up to the limit | 11 datagrams, reply 58.3 kB | client: `WalkDevice` |
| `POST /api/snmp/walk` | live: snmp | 0 | 0 | ≥ 1 | objects under the walked OID, up to the limit | 11 datagrams, reply 58.3 kB | none |

### Device MIBs and profiles

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `GET /api/devices/{id}/mibs` | live: storage | 0 | 0 | 0 | assignments of the device | reply 0.6 kB | `app.js`: `loadDeviceMIBs`, `showBulkAssignMIBModal`; client: `DeviceMIBs` |
| `POST /api/devices/{id}/mibs` | live: prometheus | 1 | 2 | 0 | the assignment's poller call, then the estimate in the reply: every `oid` label value of the device, and every learned table | Prometheus 29.2 kB, poller 0.6 kB, reply 0.1 kB | `app.js`: `assignMIBToDevice`; client: `AssignMIBToDevice` |
| `DELETE /api/devices/{id}/mibs/{mibId}` | live: storage | 0 | 1 | 0 | one poller call | poller < 0.1 kB, reply empty | `app.js`: `removeMIBFromDevice`; client: `RemoveMIBFromDevice` |
| `GET /api/devices/{id}/mibs/{mibId}/assignment` | live: storage | 0 | 0 | 0 | one record | reply < 0.1 kB | client: `DeviceMIBAssignment` |
| `PUT /api/devices/{id}/mibs/{mibId}/assignment` | live: storage | 0 | 1 | 0 | one poller call | poller < 0.1 kB, reply < 0.1 kB | `app.js`: `saveMibAssignment`; client: `SetDeviceMIBAssignment` |
| `GET /api/devices/{id}/mibs/{mibId}/estimate` | live: prometheus | 1 | 1 | 0 | every `oid` label value of the device, and every learned table | Prometheus 29.2 kB, poller 0.6 kB, reply 0.2 kB | `app.js`: `confirmEnableMib`; client: `EstimateMIBSeries` |
| `GET /api/devices/{id}/mibs/{mibId}/objects` | live: prometheus | 1 | 1 | 0 | as the estimate, and the module's objects | Prometheus 29.2 kB, poller 0.6 kB, reply 4.5 kB | `app.js`: `loadMibObjectPlan`; client: `SearchDeviceMIBObjects` |
| `GET /api/devices/{id}/profiles` | live: storage | 0 | 0 | 0 | assignments of the device | reply 0.1 kB | `app.js`: `loadDeviceProfiles`; client: `DeviceProfiles` |
| `POST /api/devices/{deviceId}/profiles/{profileId}` | live: storage | 0 | 1 | 0 | one poller call | poller < 0.1 kB, reply empty | `app.js`: `assignProfileToDevice`; client: `AssignProfileToDevice` |
| `DELETE /api/devices/{deviceId}/profiles/{profileId}` | live: storage | 0 | 1 | 0 | one poller call | poller < 0.1 kB, reply empty | `app.js`: `removeProfileFromDevice`; client: `RemoveProfileFromDevice` |

### Profiles

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `GET /api/profiles` | live: storage | 0 | 0 | 0 | profiles stored | reply 0.2 kB | `app.js`: `loadProfiles`, `showAssignProfileModal`; client: `ListProfiles` |
| `POST /api/profiles` | live: storage | 0 | 0 | 0 | one record | reply 0.1 kB | `app.js`: `saveProfile`; client: `CreateProfile` |
| `GET /api/profiles/{id}` | live: storage | 0 | 0 | 0 | one record | reply 0.1 kB | `app.js`: `showProfileDetails`, `showEditProfileModal`; client: `GetProfile` |
| `PUT /api/profiles/{id}` | live: storage | 0 | 0 | 0 | one record | reply 0.1 kB | `app.js`: `saveProfile`; client: `UpdateProfile` |
| `DELETE /api/profiles/{id}` | live: storage | 0 | 0 | 0 | one record and its assignments; one poller call per device with the profile, and the fixture's has none | reply empty | `app.js`: `deleteProfile`; client: `DeleteProfile` |
| `GET /api/profiles/{id}/mibs` | live: storage | 0 | 0 | 0 | assignments of the profile | reply 0.3 kB | `app.js`: `loadProfileMIBs`; client: `ProfileMIBs` |
| `POST /api/profiles/{id}/mibs` | live: storage | 0 | 1 | 0 | one poller call per device with the profile; the fixture has one | poller < 0.1 kB, reply empty | `app.js`: `assignMIBToProfile`; client: `AddMIBToProfile` |
| `DELETE /api/profiles/{id}/mibs/{mibId}` | live: storage | 0 | 1 | 0 | one poller call per device with the profile; the fixture has one | poller < 0.1 kB, reply empty | `app.js`: `removeMIBFromProfile`; client: `RemoveMIBFromProfile` |
| `GET /api/profiles/{id}/mibs/{mibId}/assignment` | live: storage | 0 | 0 | 0 | one record | reply < 0.1 kB | client: `ProfileMIBAssignment` |
| `PUT /api/profiles/{id}/mibs/{mibId}/assignment` | live: storage | 0 | 1 | 0 | one poller call per device with the profile; the fixture has one | poller < 0.1 kB, reply < 0.1 kB | `app.js`: `saveMibAssignment`; client: `SetProfileMIBAssignment` |
| `GET /api/profiles/{id}/devices` | live: storage | 0 | 0 | 0 | devices with the profile | reply 0.2 kB | `app.js`: `loadProfileDevices`; client: `ProfileDevices` |

### Alarms and learned tables

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `GET /api/alarms` | state | 0 | 0 | 0 | none: the [alarm evaluator](#collectors) holds the answer | reply < 0.1 kB | `app.js`: `refreshAlarms` |
| `GET /api/learned-tables` | state | 0 | 1 | 0 | tables the poller has learned | poller 0.6 kB, reply 0.6 kB | client: `LearnedTables` |

### MIBs

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `POST /api/mibs/import` | live: storage | 4 | 0 | 0 | parsing the module; the queries refill the [metric catalog](#collectors) after it is stored, and the reply does not wait for them | Prometheus 3.8 kB, reply 0.4 kB | `app.js`: `handleMIBUpload`; client: `ImportMIBFile` |
| `GET /api/mibs` | live: storage | 0 | 0 | 0 | MIBs stored | reply 0.5 kB | `app.js`: `loadStoredMIBs`, `showAssignMIBModal`, `showAssignMIBToProfileModal`, `showBulkAssignMIBModal`, `loadMIBsAccordion`; client: `SearchMIBs` |
| `GET /api/mibs?filter=available` | live: prometheus | 1 | 1 | 0 | every metric name Prometheus holds, and every object of every stored module | Prometheus 0.6 kB, poller 0.6 kB, reply 0.2 kB | client: `SearchMIBs` |
| `GET /api/mibs?filter=available&device=` | live: prometheus | 1 | 0 | 0 | the device's metric names, and every object of every stored module | Prometheus 0.6 kB, reply 0.2 kB | `app.js`: `startDashboardRefresh`; client: `SearchMIBs` |
| `GET /api/mibs/{id}` | live: storage | 0 | 0 | 0 | objects in the module | reply 3.2 kB | `app.js`: `fetchMIBDetail`; client: `SearchMIBObjects` |
| `DELETE /api/mibs/{id}` | live: storage | 0 | 0 | 0 | the record and the module's objects | reply empty | `app.js`: `deleteMIB`; client: `DeleteMIB` |
| `PUT /api/mibs/{id}/tags` | live: storage | 0 | 0 | 0 | one record | reply 0.3 kB | `app.js`: `saveTagsEdit`; client: `SetMIBTags` |
| `GET /api/mibs/{id}/tables` | live: storage | 0 | 0 | 0 | objects in the module | reply 2.0 kB | client: `MIBTables` |
| `GET /api/mibs/{name}` | live: storage | 0 | 0 | 0 | objects in the module | not measured | none |

### Dashboards

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `GET /api/mibs/{id}/dashboard` | live: prometheus | 3 | 0 | 0 | 1 query for the metric names, then 1 per table; 4 more while the [metric catalog](#collectors) is unfilled | Prometheus 172.3 kB, reply 4.0 kB | none |
| `POST /api/dashboards/generate` | live: prometheus | 3 | 0 | 0 | 1 query for the metric names, then 1 per table; 4 more while the [metric catalog](#collectors) is unfilled | Prometheus 172.3 kB, reply 4.0 kB | none |
| `GET /api/devices/{id}/dashboard` | live: prometheus | 3 | 0 | 0 | 1 query for the metric names, then 1 per table; 4 more while the [metric catalog](#collectors) is unfilled | Prometheus 172.3 kB, reply 4.0 kB | `app.js`: `generateDeviceDashboard`, `loadDeviceDashboards` |

### Metrics

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `POST /api/metrics/query` | live: prometheus | 1 | 0 | 0 | series × points; the step depends on the time range (6 h at 30 s in the fixture) | Prometheus 1,654.2 kB, reply 1,653.9 kB | `app.js`: `loadChartData`, `backfillPanel`; client: `QueryRange` |
| `POST /api/metrics/instant` | live: prometheus | 1 | 0 | 0 | series the query returns | Prometheus 21.6 kB, reply 22.6 kB | client: `QueryInstant` |
| `POST /api/metrics/instant` (`label_values`) | live: prometheus | 2 | 0 | 0 | rows of the label, and the info metrics that name them | Prometheus 7.5 kB, reply 4.3 kB | client: `QueryInstant` |
| `POST /api/metrics/system-info` | live: prometheus | 1 | 0 | 0 | one series | Prometheus 0.2 kB, reply 0.1 kB | client: `SystemInfo` |

### Configuration

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `GET /api/poller/config` | live: storage | 0 | 0 | 0 | devices, and the modules assigned to them | reply 0.3 kB | client: `PollerConfig` |
| `GET /api/config/export` | live: storage | 0 | 0 | 0 | the whole configuration and the MIB sources | reply 1.2 kB | `app.js`: `exportConfiguration`; client: `ExportConfigBundle` |
| `POST /api/config/import` | live: storage | 0 | 0 | 0 | dry run: the bundle's size | reply 0.4 kB | `app.js`: `postConfigBundle`; client: `ImportConfigBundle` |
| `POST /api/config/import?apply=true` | live: storage | 8 | 1 | 0 | 1 poller call per device removed and per device in the bundle, and 4 queries per MIB source in it, which refill the [metric catalog](#collectors) after the source is stored; the fixture has 1 device and 2 sources | Prometheus 7.6 kB, poller < 0.1 kB, reply 0.6 kB | `app.js`: `postConfigBundle`; client: `ImportConfigBundle` |

### WebSocket and static UI

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `GET /ws` | live: prometheus | per round | 0 | 0 | not per request: see [Collectors](#collectors) | not measured | `app.js`: `connectWebSocket` |
| `GET /` | state | 0 | 0 | 0 | files compiled into the binary | not measured | none |

### Notes

- `GET /ws`, `GET /api/mibs/{name}` and `GET /` have no figure. The first is a
  stream. The fixture replaces what the other two serve with a short stand-in.
- `POST /api/metrics/query` was measured with one metric of 125 series over 6
  hours, which is 721 points per series.
- The two `POST /api/metrics/instant` rows are the two forms of its `query`
  field: a PromQL expression, and `label_values(…)`.
- `GET /api/devices/status` makes one poller call for all devices, not one per
  device.
- Adding a MIB to a profile or removing one, changing the settings of a
  profile's MIB, and deleting a profile each make one poller call per device
  with the profile. Changing the profile itself makes none.

## Collectors

Three parts of the web UI query Prometheus without a request, or for many
requests at once. Each has its own timer. None follows a poll.

| Collector | Serves | Round | Prometheus queries per round |
|---|---|---|---|
| `ws.Hub.streamMetrics` (`internal/webui/websocket/hub.go`) | `GET /ws` | `webui.stream_interval`, 5 s by default | One per distinct query subscribed to, however many browsers subscribe to it. At most 32 run at once |
| `alarm.Evaluator` (`internal/webui/alarm/evaluator.go`) | `GET /api/alarms` | 15 s | One per alarm rule, one after the other. None without rules |
| `catalogCache` (`internal/webui/api/catalog_cache.go`) | the dashboard routes | 5 min | 4 |

- **Stream.** A query whose reading has been steady for several rounds is sent
  every second round. A round is skipped while the one before it still runs.
- **Alarms.** The first round runs at start.
- **Metric catalog.** It is not filled at start. The first dashboard request
  fills it and waits for the 4 queries, unless the timer or an import has filled
  it already. The timer refreshes it every round. A MIB
  import refreshes it too, once per module, after the module is stored. In the
  fixture the 4 queries return 3.8 kB.

The browser also repeats requests on timers. It reads `/api/alarms` every 15
seconds. While a dashboard is open it reads the device's status and
`/api/mibs?filter=available&device=` at the refresh interval, 30 seconds unless
the user chooses another. On the overview it reads `/api/devices/status` instead.
Each open browser adds its own requests.

## Poller control API routes

These are the routes `cmd/go-netmon` serves. The table is read from the code: no
test checks it, and no cost was measured.

| Method and path | Class | Answer comes from |
|---|---|---|
| any `/health` | state | a constant |
| `GET /api/poller/devices` | state | the devices and the status of their last poll, in memory |
| `POST /api/poller/devices` | state | registers the device in memory |
| `PUT /api/poller/devices/{name}` | state | replaces the device in memory |
| `DELETE /api/poller/devices/{name}` | state | removes the device from memory |
| `GET /api/poller/devices/{name}/status` | state | the status of the last poll, in memory |
| any `/api/devices` | state | the configuration read at start |
| any `/api/oid-learner/tables` | state | the tables learned from polls, in memory |
| `POST /api/dashboards/generate` | live: storage | MIB storage. Writes dashboard files |
| any `/api/dashboards/list` | live: storage | MIB storage |

None of them contacts a device or queries Prometheus during the request.

The poller holds each device's status, its learned tables and, in the exporter,
the newest accepted timestamp and value of each series. No route serves the last
of these.

## Against a real Prometheus

`TestEndpointCostAgainstPrometheus` in `test/integration/endpoint_cost_test.go`
polls the simulated device, writes to a real Prometheus and requests the
Prometheus-backed endpoints through a counting proxy. It checks the number of
queries against the tables above and logs the bytes and the duration of each
request. It runs with the integration stack (`make test-integration`), which
needs Docker.

One run in CI, with one simulated device of two interfaces:

| Method and path | Queries | From Prometheus | Reply | Duration |
|---|---|---|---|---|
| `POST /api/metrics/query` | 1 | 570 B | 506 B | 1.2 ms |
| `POST /api/metrics/instant` | 1 | 572 B | 532 B | 0.6 ms |
| `POST /api/metrics/system-info` | 1 | 589 B | 501 B | 0.7 ms |
| `GET /api/devices/{id}/dashboard` | 2 | 11,153 B | 23,816 B | 2.2 ms |
| `GET /api/mibs/{id}/dashboard` | 2 | 11,153 B | 23,320 B | 1.9 ms |

The device had been polled once, so the range query returns few points. The
sizes grow with the device as the tables above state. The durations are those of
a small Prometheus on the same host, not of a deployed one.
