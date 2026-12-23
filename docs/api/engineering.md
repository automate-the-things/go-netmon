# Endpoint audit

## Management API routes

### Devices

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `GET /api/devices` | live: storage | 0 | 0 | 0 | devices stored | not measured | `app.js`: `loadStoredDevices`, `loadDevices`; client: `ListDevices`, `Health` |
| `POST /api/devices` | live: storage | 0 | 1 | 0 | one poller call | not measured | `app.js`: `saveDevice`; client: `CreateDevice` |
| `GET /api/devices/{id}` | live: storage | 0 | 0 | 0 | one record | not measured | `app.js`: `showDeviceDetails`, `showEditDeviceModal`; client: `GetDevice` |
| `PUT /api/devices/{id}` | live: storage | 0 | 1 | 0 | one poller call | not measured | `app.js`: `saveDevice`; client: `UpdateDevice` |
| `DELETE /api/devices/{id}` | live: storage | 0 | 1 | 0 | one poller call | not measured | `app.js`: `deleteDevice`; client: `DeleteDevice` |

### Device status

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `GET /api/devices/{id}/status` | state | 0 | 1 | 0 | one poller call | not measured | `app.js`: `fetchAndDisplayDeviceStatus`; client: `DeviceStatus` |
| `GET /api/devices/status` | state | 0 | 1 | 0 | one poller call whatever the number of devices; the poller's reply grows with it | not measured | `app.js`: `fetchFleetPage` |
| `GET /api/devices/status/{name}` | state | 0 | 1 | 0 | one poller call | not measured | none |

### SNMP test and walk

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `POST /api/devices/{id}/test-snmp` | live: snmp | 0 | 0 | ≥ 1 | one GET; the device's timeout and retries | not measured | `app.js`: `testSNMPConnection`; client: `TestDeviceSNMP` |
| `POST /api/snmp/test` | live: snmp | 0 | 0 | ≥ 1 | one GET; the device's timeout and retries | not measured | client: `TestSNMP` |
| `GET /api/devices/{id}/walk` | live: snmp | 0 | 0 | ≥ 1 | objects under the walked OID, up to the limit | not measured | client: `WalkDevice` |
| `POST /api/snmp/walk` | live: snmp | 0 | 0 | ≥ 1 | objects under the walked OID, up to the limit | not measured | none |

### Device MIBs and profiles

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `GET /api/devices/{id}/mibs` | live: storage | 0 | 0 | 0 | assignments of the device | not measured | `app.js`: `loadDeviceMIBs`, `showBulkAssignMIBModal`; client: `DeviceMIBs` |
| `POST /api/devices/{id}/mibs` | live: prometheus | 1 | 2 | 0 | the assignment's poller call, then the estimate in the reply: every `oid` label value of the device, and every learned table | not measured | `app.js`: `assignMIBToDevice`; client: `AssignMIBToDevice` |
| `DELETE /api/devices/{id}/mibs/{mibId}` | live: storage | 0 | 1 | 0 | one poller call | not measured | `app.js`: `removeMIBFromDevice`; client: `RemoveMIBFromDevice` |
| `GET /api/devices/{id}/mibs/{mibId}/assignment` | live: storage | 0 | 0 | 0 | one record | not measured | client: `DeviceMIBAssignment` |
| `PUT /api/devices/{id}/mibs/{mibId}/assignment` | live: storage | 0 | 1 | 0 | one poller call | not measured | `app.js`: `saveMibAssignment`; client: `SetDeviceMIBAssignment` |
| `GET /api/devices/{id}/mibs/{mibId}/estimate` | live: prometheus | 1 | 1 | 0 | every `oid` label value of the device, and every learned table | not measured | `app.js`: `confirmEnableMib`; client: `EstimateMIBSeries` |
| `GET /api/devices/{id}/mibs/{mibId}/objects` | live: prometheus | 1 | 1 | 0 | as the estimate, and the module's objects | not measured | `app.js`: `loadMibObjectPlan`; client: `SearchDeviceMIBObjects` |
| `GET /api/devices/{id}/profiles` | live: storage | 0 | 0 | 0 | assignments of the device | not measured | `app.js`: `loadDeviceProfiles`; client: `DeviceProfiles` |
| `POST /api/devices/{deviceId}/profiles/{profileId}` | live: storage | 0 | 1 | 0 | one poller call | not measured | `app.js`: `assignProfileToDevice`; client: `AssignProfileToDevice` |
| `DELETE /api/devices/{deviceId}/profiles/{profileId}` | live: storage | 0 | 1 | 0 | one poller call | not measured | `app.js`: `removeProfileFromDevice`; client: `RemoveProfileFromDevice` |

### Profiles

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `GET /api/profiles` | live: storage | 0 | 0 | 0 | profiles stored | not measured | `app.js`: `loadProfiles`, `showAssignProfileModal`; client: `ListProfiles` |
| `POST /api/profiles` | live: storage | 0 | 0 | 0 | one record | not measured | `app.js`: `saveProfile`; client: `CreateProfile` |
| `GET /api/profiles/{id}` | live: storage | 0 | 0 | 0 | one record | not measured | `app.js`: `showProfileDetails`, `showEditProfileModal`; client: `GetProfile` |
| `PUT /api/profiles/{id}` | live: storage | 0 | 0 | 0 | one record | not measured | `app.js`: `saveProfile`; client: `UpdateProfile` |
| `DELETE /api/profiles/{id}` | live: storage | 0 | 0 | 0 | one record and its assignments | not measured | `app.js`: `deleteProfile`; client: `DeleteProfile` |
| `GET /api/profiles/{id}/mibs` | live: storage | 0 | 0 | 0 | assignments of the profile | not measured | `app.js`: `loadProfileMIBs`; client: `ProfileMIBs` |
| `POST /api/profiles/{id}/mibs` | live: storage | 0 | 0 | 0 | one record; the poller is not told | not measured | `app.js`: `assignMIBToProfile`; client: `AddMIBToProfile` |
| `DELETE /api/profiles/{id}/mibs/{mibId}` | live: storage | 0 | 0 | 0 | one record; the poller is not told | not measured | `app.js`: `removeMIBFromProfile`; client: `RemoveMIBFromProfile` |
| `GET /api/profiles/{id}/mibs/{mibId}/assignment` | live: storage | 0 | 0 | 0 | one record | not measured | client: `ProfileMIBAssignment` |
| `PUT /api/profiles/{id}/mibs/{mibId}/assignment` | live: storage | 0 | 1 | 0 | one poller call per device with the profile; the fixture has one | not measured | `app.js`: `saveMibAssignment`; client: `SetProfileMIBAssignment` |
| `GET /api/profiles/{id}/devices` | live: storage | 0 | 0 | 0 | devices with the profile | not measured | `app.js`: `loadProfileDevices`; client: `ProfileDevices` |

### Alarms and learned tables

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `GET /api/alarms` | state | 0 | 0 | 0 | none: the [alarm evaluator](#collectors) holds the answer | not measured | `app.js`: `refreshAlarms` |
| `GET /api/learned-tables` | state | 0 | 1 | 0 | tables the poller has learned | not measured | client: `LearnedTables` |

### MIBs

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `POST /api/mibs/import` | live: storage | 4 | 0 | 0 | parsing the module; the queries refill the [metric catalog](#collectors) after it is stored, and the reply does not wait for them | not measured | `app.js`: `handleMIBUpload`; client: `ImportMIBFile` |
| `GET /api/mibs` | live: storage | 0 | 0 | 0 | MIBs stored | not measured | `app.js`: `loadStoredMIBs`, `showAssignMIBModal`, `showAssignMIBToProfileModal`, `showBulkAssignMIBModal`, `loadMIBsAccordion`; client: `SearchMIBs` |
| `GET /api/mibs?filter=available` | live: prometheus | 1 | 1 | 0 | every metric name Prometheus holds, and every object of every stored module | not measured | client: `SearchMIBs` |
| `GET /api/mibs?filter=available&device=` | live: prometheus | 1 | 0 | 0 | the device's metric names, and every object of every stored module | not measured | `app.js`: `startDashboardRefresh`; client: `SearchMIBs` |
| `GET /api/mibs/{id}` | live: storage | 0 | 0 | 0 | objects in the module | not measured | `app.js`: `fetchMIBDetail`; client: `SearchMIBObjects` |
| `DELETE /api/mibs/{id}` | live: storage | 0 | 0 | 0 | the record and the module's objects | not measured | `app.js`: `deleteMIB`; client: `DeleteMIB` |
| `PUT /api/mibs/{id}/tags` | live: storage | 0 | 0 | 0 | one record | not measured | `app.js`: `saveTagsEdit`; client: `SetMIBTags` |
| `GET /api/mibs/{id}/tables` | live: storage | 0 | 0 | 0 | objects in the module | not measured | client: `MIBTables` |
| `GET /api/mibs/{name}` | live: storage | 0 | 0 | 0 | objects in the module | not measured | none |

### Dashboards

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `GET /api/mibs/{id}/dashboard` | live: prometheus | 3 | 0 | 0 | 1 query for the metric names, then 1 per table; 4 more while the [metric catalog](#collectors) is unfilled | not measured | none |
| `POST /api/dashboards/generate` | live: prometheus | 3 | 0 | 0 | 1 query for the metric names, then 1 per table; 4 more while the [metric catalog](#collectors) is unfilled | not measured | none |
| `GET /api/devices/{id}/dashboard` | live: prometheus | 3 | 0 | 0 | 1 query for the metric names, then 1 per table; 4 more while the [metric catalog](#collectors) is unfilled | not measured | `app.js`: `generateDeviceDashboard`, `loadDeviceDashboards` |

### Metrics

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `POST /api/metrics/query` | live: prometheus | 1 | 0 | 0 | series × points; the step depends on the time range (6 h at 30 s in the fixture) | not measured | `app.js`: `loadChartData`, `backfillPanel`; client: `QueryRange` |
| `POST /api/metrics/instant` | live: prometheus | 1 | 0 | 0 | series the query returns | not measured | client: `QueryInstant` |
| `POST /api/metrics/instant` (`label_values`) | live: prometheus | 2 | 0 | 0 | rows of the label, and the info metrics that name them | not measured | client: `QueryInstant` |
| `POST /api/metrics/system-info` | live: prometheus | 1 | 0 | 0 | one series | not measured | client: `SystemInfo` |

### Configuration

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `GET /api/poller/config` | live: storage | 0 | 0 | 0 | devices, and the modules assigned to them | not measured | client: `PollerConfig` |
| `GET /api/config/export` | live: storage | 0 | 0 | 0 | the whole configuration and the MIB sources | not measured | `app.js`: `exportConfiguration`; client: `ExportConfigBundle` |
| `POST /api/config/import` | live: storage | 0 | 0 | 0 | dry run: the bundle's size | not measured | `app.js`: `postConfigBundle`; client: `ImportConfigBundle` |
| `POST /api/config/import?apply=true` | live: storage | 8 | 1 | 0 | 1 poller call per device removed and per device in the bundle, and 4 queries per MIB source in it, which refill the [metric catalog](#collectors) after the source is stored; the fixture has 1 device and 2 sources | not measured | `app.js`: `postConfigBundle`; client: `ImportConfigBundle` |

### WebSocket and static UI

| Method and path | Class | Prometheus | Poller | SNMP | Cost driver | Measured | Callers |
|---|---|---|---|---|---|---|---|
| `GET /ws` | live: prometheus | per round | 0 | 0 | not per request: see [Collectors](#collectors) | not measured | `app.js`: `connectWebSocket` |
| `GET /` | state | 0 | 0 | 0 | files compiled into the binary | not measured | none |
