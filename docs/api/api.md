# HTTP API

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

go-netmon serves two HTTP APIs.

| API | Binary | Default listener | Used by |
|---|---|---|---|
| [Management API](#management-api) | `cmd/webui` | `:8080` | browser UI, `netmon` CLI, `pkg/client` |
| [Poller control API](#poller-control-api) | `cmd/go-netmon` | `0.0.0.0:8080` | the web UI service |

The poller also serves Prometheus metrics on a [separate listener](#metrics-listener).
The Go client is described in [sdk.md](sdk.md) and the CLI in [cli.md](../cli/cli.md).

## Conventions

**Authentication.** Neither API authenticates or authorises a caller. Restrict
access at the network. Some routes still return SNMP credentials in clear text,
among them those in
[snmp-credentials/architecture.md](../snmp-credentials/architecture.md#web-ui-api).

**Data source.** Each endpoint table states where the answer comes from:

| Source | Meaning |
|---|---|
| storage | The web UI's own record store, or MIB files on disk |
| poller state | State the poller holds from its polls, read over HTTP. No device is contacted |
| memory | State held in the serving process |
| live Prometheus | One or more Prometheus queries per request |
| live SNMP | The device is contacted during the request |

The [endpoint audit](engineering.md) counts the queries, poller calls and SNMP
requests each endpoint makes.

**Request bodies** are JSON unless stated. IDs in paths are decimal integers.

**Management API errors** are plain text with the HTTP status. Two exceptions:

- `/api/config/export` and `/api/config/import` answer JSON:
  `{"kind", "message", "problems"?, "missing_modules"?, "schema_version"?, "supported_schema_version"?}`.
  A problem is `{"scope", "subject"?, "field"?, "value"?, "reason"}`.
- SNMP test and walk failures answer the normal JSON response body with
  `success: false` and a non-2xx status.

**Poller API errors** are JSON: `{"error", "message"?}`. A wrong method on a
device route answers `405` with an empty body. The dashboard routes answer plain text.

**Narrowing and paging.** Endpoints marked *paged* accept:

| Query parameter | Meaning |
|---|---|
| `search` | Case-insensitive match |
| `limit` | Maximum entries returned |
| `offset` | Entries to skip |

When any narrowing parameter is present, the response gains
`page: {"total", "matched", "count", "offset", "limit"}`. A negative or
non-numeric `limit` or `offset`, a non-boolean flag, or an `offset` past the end
answers `400`. `GET /api/devices/status` differs: an `offset` past the end answers
`200` with an empty list, and `offset` without `limit` is ignored.

**Records that cannot be read.** `404` means that a record does not exist, and
`500` that the storage read failed. These routes answer `404` for both:
`GET /api/profiles/{id}`, `GET /api/mibs/{id}` with its `tables` and `dashboard`,
the device and MIB dashboards, and the `estimate` and `objects` of a device's MIB.
Updates and deletes answer `500` for both, and the text tells them apart.

**Time limits.** The web UI server's read and write timeouts are 15 s
(`ServerReadTimeout` and `ServerWriteTimeout` in `internal/webui/api/timeouts.go`).
Configuration import extends its own deadline to 10 minutes (`ConfigImportBudget`).
SNMP walk extends its own to 55 seconds (`WalkWriteTimeout`): see
[SNMP](#snmp-test-and-walk). How the limits fit together is in
[web-ui/engineering.md](../web-ui/engineering.md#timeout-budget).

## Management API

Routes are registered in `(*Server).routes` in `internal/webui/api/server.go`.
The Handler column names the method of `Server` and its file in
`internal/webui/api/`.

### Devices

| Method and path | Success | Errors | Source | Handler |
|---|---|---|---|---|
| `GET /api/devices` | 200 `{"devices": [Device]}` | 500 | storage | `handleListDevices` in `device.go` |
| `POST /api/devices` | 201 Device | 400, 500 | storage, then poller | `handleCreateDevice` in `device.go` |
| `GET /api/devices/{id}` | 200 Device | 400, 404, 500 | storage | `handleGetDevice` in `device.go` |
| `PUT /api/devices/{id}` | 200 Device | 400, 500 | storage, then poller | `handleUpdateDevice` in `device.go` |
| `DELETE /api/devices/{id}` | 204 | 400, 500, 503 | poller, then storage | `handleDeleteDevice` in `device.go` |

Device:

| Field | Type | Notes |
|---|---|---|
| `id` | integer | Assigned by the server |
| `name` | string | Required, unique |
| `address` | string | Required. Host or IP |
| `snmp_version` | string | Required. `1`, `2c`, `3`, `v1`, `v2c` or `v3`. Case and surrounding space are ignored, and the lower-case form without spaces is stored. Any other value answers `400`. A FIPS build accepts only `3` and `v3` |
| `port` | integer | `161` when omitted |
| `community` | string | Request only. SNMPv1 and v2c |
| `username`, `auth_protocol`, `priv_protocol` | string | SNMPv3. A FIPS build refuses `MD5`, `SHA` and `DES` |
| `auth_password`, `priv_password` | string | Request only. SNMPv3 |
| `community_set`, `auth_password_set`, `priv_password_set` | boolean | Response only. Whether the device has the credential |
| `poll_interval` | integer | Seconds, at least 1. Omit to inherit the poller's default |
| `enabled` | boolean | Default `true` |
| `created_at` | timestamp | Response only |
| `effective_poll_interval` | integer | Response only. Seconds actually used |
| `warnings` | string array | Response only. For example, an interval shorter than the SNMP timeout budget |

- **Create** answers `400` for bad JSON, a missing required field, an invalid
  interval, an unsupported version, or a version or protocol the build refuses, and `500` for a name already in use. The device is stored even when the
  poller cannot be reached; that failure is logged and is not in the response.
- **Get** answers `400` when the ID is too large, `404` for an unknown ID, and
  `500` when the stored record cannot be read.
- **Update** replaces the record. An omitted `enabled` keeps the stored value, and
  so does an omitted or empty credential. Every other omitted field is reset,
  including port and interval: send the whole device. A credential that the
  version and the protocols do not use is dropped. It answers `400` for the same
  reasons as create, and when it changes the address or the port without every
  credential the device uses; the answer names the missing ones. An unknown ID or
  a name already in use answers `500`. A poller failure is only logged.
- **Disabled devices** are not registered with the poller. Disabling a device
  removes it from the poller.
- **Delete** detaches the device from the poller first, within 5 s. If that fails
  the answer is `503` and the record is kept. A device the poller does not hold
  counts as detached. An unknown ID answers `500`.

See [devices/engineering.md](../devices/engineering.md) for the full rules.

### Device status

| Method and path | Success | Errors | Source | Handler |
|---|---|---|---|---|
| `GET /api/devices/{id}/status` | 200 DeviceStatus | 400, 404, 500, 503 | poller state | `handleGetDeviceStatus` in `device_status.go` |
| `GET /api/devices/status/{name}` | 200 DeviceStatus | 404, 503 | poller state | `handleGetDeviceStatusByName` in `device_status.go` |
| `GET /api/devices/status` | 200 fleet status | 400, 500 | storage and poller state | `handleFleetStatus` in `fleet_status.go` |

DeviceStatus is defined under the [poller control API](#devicestatus).

Fleet status is *paged* by `search`, `limit` and `offset`, and also accepts `state`. It
makes one poller call for all devices, and answers `200` when the poller is down.
`search` matches the name, the address and the state. A negative or non-numeric
`limit` or `offset` answers `400`. `configured` and `summary` count every stored
device, whatever the filters.

```json
{
  "devices": [
    {"id": 1, "name": "router-1", "address": "router-1.example.com",
     "state": "ok", "enabled": true, "effective_poll_interval": 60, "status": {}}
  ],
  "total": 1,
  "configured": 1,
  "summary": {"ok": 1}
}
```

An entry may also carry `poll_interval` and `error`. This endpoint reports
`total` and `configured` in place of a `page` object.

| `state` | Meaning |
|---|---|
| `ok` | The last poll succeeded |
| `failing` | The last poll failed, but the device answered |
| `unreachable` | The device answered nothing |
| `never_polled` | Registered, first poll not finished |
| `not_registered` | Stored and enabled, but not held by the poller |
| `disabled` | Polling is turned off |
| `unknown` | The poller could not be asked |

### SNMP test and walk

| Method and path | Success | Errors | Source | Handler |
|---|---|---|---|---|
| `POST /api/devices/{id}/test-snmp` | 200 test result | 400, 404, 500, 502, 504 | live SNMP | `handleTestSNMPConnection` in `snmp_tester.go` |
| `POST /api/snmp/test` | 200 test result | 400, 502, 504 | live SNMP | `handleTestSNMPDirect` in `snmp_tester.go` |
| `GET /api/devices/{id}/walk?oid=&limit=` | 200 walk result | 400, 404, 500, 502, 504 | live SNMP | `handleWalkDevice` in `snmp_walk.go` |
| `POST /api/snmp/walk` | 200 walk result | 400, 502, 504 | live SNMP | `handleWalkDirect` in `snmp_walk.go` |

These endpoints contact the device by design. `400` means the request or
credentials were rejected before a reply was possible, `504` that the device did
not answer in time, and `502` any other failure.

Request body of the two `POST /api/snmp/*` endpoints:

| Field | Notes |
|---|---|
| `address` | Required. A port in the address wins over `port` |
| `snmp_version` | Test defaults to `v2c`. Walk has no default and answers `400` when it is empty |
| `port` | Default `161` |
| `community` | SNMPv1 and v2c |
| `username`, `auth_protocol`, `auth_password`, `priv_protocol`, `priv_password` | SNMPv3 |
| `timeout` | Test only: seconds for the whole test, at most the 8 s budget. `0` uses the budget, a negative value answers `400`. Walk ignores it |
| `oid`, `limit` | Walk only. A `limit` of `0` uses the default |

Test result: `{"success", "message", "device"?, "address"?, "duration",
"results"?: [{"oid", "name", "type", "value"}], "error"?, "timed_out"?,
"rejected"?, "sys_descr"?, "sys_name"?, "sys_uptime"?, "sys_contact"?,
"sys_location"?}`. A test uses a 2 s timeout, 2 retries and an 8 s budget.
A `timeout` below 6 s shortens each attempt so that all three fit.

Walk result: `{"success", "message"?, "device"?, "address"?, "root", "count",
"truncated"?, "duration", "varbinds": [{"oid", "name"?, "module"?, "type",
"value"}], "error"?, "timed_out"?, "rejected"?}`. The default root is `1.3.6.1`.
The root must be numeric.
The default limit is 500 and values above 20000 are clamped to 20000. A negative
`limit` answers `400`, and so does `0` in the query of the `GET` route. A walk may
take 50 s (`WalkBudget`). A longer one is stopped and answers
`504` with `timed_out: true`. Narrow the root or the limit for a slow device.

### Device MIBs

| Method and path | Success | Errors | Source | Handler |
|---|---|---|---|---|
| `GET /api/devices/{id}/mibs` | 200 `{"direct_mibs", "all_mibs"}` | 400, 500 | storage | `handleGetDeviceMIBs` in `device.go` |
| `POST /api/devices/{id}/mibs` | 200 assignment result | 400, 500 | storage, poller state, live Prometheus | `handleAssignMIBToDevice` in `device.go` |
| `DELETE /api/devices/{id}/mibs/{mibId}` | 204 | 400, 500 | storage, then poller | `handleRemoveMIBFromDevice` in `device.go` |
| `GET /api/devices/{id}/mibs/{mibId}/assignment` | 200 Assignment | 400, 404, 500 | storage | `handleGetDeviceMIBAssignment` in `assignment.go` |
| `PUT /api/devices/{id}/mibs/{mibId}/assignment` | 200 Assignment | 400, 404, 500 | storage, then poller | `handleSetDeviceMIBAssignment` in `assignment.go` |
| `GET /api/devices/{id}/mibs/{mibId}/estimate` | 200 estimate | 400, 404, 500 | storage, poller state, live Prometheus | `handleEstimateMIBSeries` in `mib_cost.go` |
| `GET /api/devices/{id}/mibs/{mibId}/objects` | 200 object plan | 400, 404, 500 | storage, poller state, live Prometheus | `handleGetDeviceMIBObjects` in `mib_objects.go` |

- `direct_mibs` are assigned to the device. `all_mibs` adds those from its
  profiles. Each entry is a MIB with an `assignment`. An unknown device gives
  empty lists.
- `POST` takes `{"mib_id"}` and returns `{"mib", "device", "objects", "pollable",
  "unresolved", "series", "warning"?}`.
- Assignment: `{"enabled", "include_oids"?, "exclude_oids"?, "include_names"?,
  "exclude_names"?, "max_oids"?}`.
- Estimate: `{"mib", "device", "series", "scalars", "columns", "instances",
  "exact", "explanation"}`. `exact` is true when the count came from Prometheus.
- The object plan is *paged* and accepts `polled=true|false`. It returns
  `{"device_id", "device", "mib_id", "mib", "assignment", "source", "total",
  "polled", "estimate", "objects", "page"?}`. `source` is `device`, `profile` or
  `default`. Each object is a [MIBObject](#mibs) plus `kind`, `polled`, `reason` and `series`.
  `kind` is `scalar`, `column`, `table` or `entry`. `reason` is `polled`,
  `not-accessible`, `not-current`, `covered-by-table-walk`, `excluded-by-filter`,
  `not-included-by-filter`, `capped-by-max-oids` or `module-disabled`.
- The two assignment routes answer `404` for a MIB that is not assigned to the
  device directly. The object plan answers `404` for one that is not assigned at all.
- Writes push the new module list to the poller. A push failure is not reported.

### Device profiles

| Method and path | Success | Errors | Source | Handler |
|---|---|---|---|---|
| `GET /api/devices/{id}/profiles` | 200 `{"profiles": [Profile]}` | 400, 500 | storage | `handleGetDeviceProfiles` in `device.go` |
| `POST /api/devices/{deviceId}/profiles/{profileId}` | 204 | 400, 500 | storage, then poller | `handleAssignProfileToDevice` in `device.go` |
| `DELETE /api/devices/{deviceId}/profiles/{profileId}` | 204 | 400, 500 | storage, then poller | `handleRemoveProfileFromDevice` in `device.go` |

### Profiles

| Method and path | Success | Errors | Source | Handler |
|---|---|---|---|---|
| `GET /api/profiles` | 200 `{"profiles": [Profile]}` | 500 | storage | `handleListProfiles` in `profile.go` |
| `POST /api/profiles` | 201 Profile | 400, 500 | storage | `handleCreateProfile` in `profile.go` |
| `GET /api/profiles/{id}` | 200 Profile | 400, 404 | storage | `handleGetProfile` in `profile.go` |
| `PUT /api/profiles/{id}` | 200 Profile | 400, 500 | storage | `handleUpdateProfile` in `profile.go` |
| `DELETE /api/profiles/{id}` | 204 | 400, 500 | storage, then poller | `handleDeleteProfile` in `profile.go` |
| `GET /api/profiles/{id}/mibs` | 200 `{"mibs"}` | 400, 500 | storage | `handleGetProfileMIBs` in `profile.go` |
| `POST /api/profiles/{id}/mibs` | 204 | 400, 500 | storage, then poller | `handleAssignMIBToProfile` in `profile.go` |
| `DELETE /api/profiles/{id}/mibs/{mibId}` | 204 | 400, 500 | storage, then poller | `handleRemoveMIBFromProfile` in `profile.go` |
| `GET /api/profiles/{id}/mibs/{mibId}/assignment` | 200 Assignment | 400, 404, 500 | storage | `handleGetProfileMIBAssignment` in `assignment.go` |
| `PUT /api/profiles/{id}/mibs/{mibId}/assignment` | 200 Assignment | 400, 404, 500 | storage, then poller | `handleSetProfileMIBAssignment` in `assignment.go` |
| `GET /api/profiles/{id}/devices` | 200 `{"devices"}` | 400, 500 | storage | `handleGetProfileDevices` in `profile.go` |

- Profile: `{"id", "name", "description", "created_at"}`. Names are unique. A
  duplicate name, and an unknown ID on update or delete, answer `500`.
- `POST .../mibs` takes `{"mib_id"}`.
- Adding or removing a profile's MIB, changing its assignment and deleting a
  profile push the new module list to the poller for every device with the
  profile. A push failure is only logged. Updating the profile itself pushes
  nothing.
- The devices listing returns stored records, without `effective_poll_interval` or `warnings`.

### MIBs

| Method and path | Success | Errors | Source | Handler |
|---|---|---|---|---|
| `POST /api/mibs/import` | 201, or 200 when replaced | 400, 409, 500 | storage; live Prometheus in the background, to refresh the metric catalog | `handleImportMIB` in `mib_import.go` |
| `GET /api/mibs` | 200 `{"mibs", "page"?}` | 400, 500 | storage; live Prometheus and poller state with `filter=available` | `handleListStoredMIBs` in `mib_handler.go` |
| `GET /api/mibs/{id}` | 200 MIB with objects | 400, 404 | storage | `handleGetStoredMIB` in `mib_handler.go` |
| `DELETE /api/mibs/{id}` | 204 | 400, 500 | storage | `handleDeleteStoredMIB` in `mib_handler.go` |
| `PUT /api/mibs/{id}/tags` | 200 `{"mib", "message"}` | 400, 500 | storage | `handleUpdateMIBTags` in `mib_import.go` |
| `GET /api/mibs/{id}/tables` | 200 `{"tables"}` | 400, 404, 500 | storage | `handleGetMIBTables` in `mib_handler.go` |
| `GET /api/mibs/{id}/dashboard?device=` | 200 Dashboard | 400, 404 | storage, live Prometheus | `handleGetMIBDashboard` in `mib_handler.go` |
| `GET /api/mibs/{name}` | 200 module detail | 404 | storage | `handleGetMIB` in `server.go` |

- MIB: `{"id", "name", "file_path", "description", "object_count", "tags"?,
  "imported_at", "refreshed_at"?}`.
- **List** is *paged* and accepts `tag` and `filter=available`, optionally with
  `device=<name>`.
- **Detail** adds `objects` and is *paged* over them. It accepts
  `pollable=true|false`. It omits `tags` and `refreshed_at`. If the
  objects cannot be read, the stored record is returned without `objects`.
- MIBObject: `oid`, `name`, `type`, `description`, `unit`, `pollable`, `access`,
  `status`, `display_hint`, `enum_values`, `is_scalar`, `is_column`, `is_table`,
  `is_index`, `table_oid`, `index`.
- **Import** is multipart with the MIB in `file` (10 MB maximum) and optional
  `tags`, a comma-separated list that applies only to a new module. `replace=true`,
  as a query parameter or a form field, replaces an imported module; without it a
  module already present answers `409`. A file that cannot be parsed answers `400`. The response is `{"mib", "replaced", "unresolved",
  "unresolved_imports", "untyped", "message"}`.
- **Delete** also removes the module's assignments. It is not pushed to the poller.
  An unknown ID answers `500`.
- **Tags** takes `{"tags": []}` and replaces the list. An unknown ID answers `500`.
- **Tables**: `{"table_oid", "table_name", "entry_oid", "entry_name",
  "index_column"?, "columns": [MIBObject]}`. Tables and
  their columns are in OID order.

### Dashboards

| Method and path | Success | Errors | Source | Handler |
|---|---|---|---|---|
| `POST /api/dashboards/generate` | 200 Dashboard | 400, 404 | storage, live Prometheus | `handleGenerateDashboard` in `dashboard_gen.go` |
| `GET /api/devices/{id}/dashboard` | 200 Dashboard | 400, 404, 500 | storage, live Prometheus | `handleGenerateDeviceDashboard` in `dashboard_gen.go` |

`generate` takes `{"device_id", "mib_ids": [], "title"?}`. The device route covers
every assigned MIB and answers `400` when there is none.
`GET /api/mibs/{id}/dashboard` requires `device`, a device name, and answers
`400` without it.

Dashboard: `{"device", "mib"?, "title", "panels", "tables"?, "mibs", "warnings",
"catalog_unavailable"?}`.

- Panel: `id`, `title`, `type` (`line`, `rate`, `state` or `text`), `metric`,
  `query`, and optionally `module`, `object`, `oid`, `kind`, `unit`,
  `description`, `series_labels`, `index_labels`, `enum`, `value_label`.
- Table: `id`, `module`?, `index_labels`, `columns`. Column: `panel_id`, `metric`,
  `kind`?, `value_label`?, `varies`, `value`?, `default`. `tables` groups
  the panels that share a module and index labels, and is omitted when no panel
  has an index.
- MIB entry: `mib`, `reporting`, `charts`, `undescribed`?, `note`?.

### Metrics

| Method and path | Success | Errors | Source | Handler |
|---|---|---|---|---|
| `POST /api/metrics/query` | 200 series array | 400, 500 | live Prometheus | `handleMetricsQuery` in `metrics.go` |
| `POST /api/metrics/instant` | 200 `{"metrics"}` | 400, 500 | live Prometheus | `handleQueryMetrics` in `server.go` |
| `POST /api/metrics/system-info` | 200 `{"device", "timestamp", "values"}` | 400, 500 | live Prometheus | `handleGetSystemInfo` in `metrics.go` |

- **query** takes `{"metric", "time_range"}`, or `start` and `end` in RFC 3339,
  both required together. It returns a bare array of
  `{"metric", "labels", "values": [[timestamp, value]]}`.

  | `time_range` | Step |
  |---|---|
  | `6h`, and any unknown value | 30 s |
  | `1d`, `24h` | 1 min |
  | `7d`, `1w` | 5 min |
  | `30d`, `1M` | 15 min |
  | `365d`, `1y` | 1 h |

- **instant** takes `{"query"}`, a PromQL expression that returns an instant
  vector. A scalar or string result answers `500`. NaN and infinite values are
  left out. `label_values({label="value"}, name)`, with at most one matcher,
  returns one entry per instance with `metric` only.
- **system-info** takes `{"device", "fields"?}`. `fields` defaults to `sys_name`,
  `sys_descr`, `sys_contact`, `sys_location` and `sys_object_id`. A device with no
  data answers `200` with empty `values`.

### Alarms and learned tables

| Method and path | Success | Errors | Source | Handler |
|---|---|---|---|---|
| `GET /api/alarms` | 200 | none | memory | `handleGetAlarms` in `alarms.go` |
| `GET /api/learned-tables` | 200 `{"tables", "stats"}` | 500, 502 | poller state | `handleGetLearnedTables` in `server.go` |

Alarms: `{"alarms": [{"id", "rule", "severity", "summary"?, "description"?,
"device"?, "labels"?, "value", "since"}], "count", "configured", "unevaluated"?}`.

Learned tables: when the web UI has no poller address, the answer is `200` with
empty `tables` and the reason in `stats.message`.

### Configuration

| Method and path | Success | Errors | Source | Handler |
|---|---|---|---|---|
| `GET /api/config/export` | 200 attachment | 400, 500 | storage | `handleExportConfig` in `config.go` |
| `POST /api/config/import` | 200 import report | 400, 409, 500 | storage, then poller when applied; live Prometheus in the background, to refresh the metric catalog | `handleImportConfig` in `config.go` |
| `GET /api/poller/config` | 200 poller configuration | 500 | storage | `handleGetPollerConfig` in `poller_config.go` |

- **Export** accepts `format=bundle` (default, gzip tar) or `json`, and
  `mibs=all` (default) or `referenced`. The header
  `X-Netmon-Missing-MIB-Sources` lists modules whose source file is missing.
  SNMPv3 fields are not exported.
- **Import** takes the raw file, or multipart field `file`. It is a dry run
  unless `apply=true`. The upload limit is 64 MB. A missing MIB answers `409` with
  kind `missing_mibs`. Error kinds: `bundle`, `schema`, `validation`,
  `mib_import` (`400`); `storage`, `safety_export` (`500`).
- Import report: `{"applied", "schema_version", "changed", "counts", "mibs",
  "profiles", "devices", "safety_export"?}`.
- **Poller configuration** is what the poller reads at start:
  `{"devices", "mib_modules", "version"}`. See [startup sync](../startup-sync/engineering.md).

The procedure is in [config-export-import/user.md](../config-export-import/user.md).

### WebSocket

`GET /ws` (`registerWebSocketRoute` in `internal/webui/api/websocket.go`) streams instant query results.
Source: live Prometheus, once per round. A round runs every
`webui.stream_interval` seconds, default 5. Any origin is accepted. A FIPS build
answers `501` with `{"error", "reason", "alternative"}`
(`internal/webui/api/websocket_fips.go`).

| Direction | `type` | Fields |
|---|---|---|
| client | `subscribe`, `unsubscribe` | `queries`, `supports` (`["all_steady"]`) |
| client | `resync` | `queries`. Asks for full snapshots |
| server | `metric_snapshot` | `query`, `metrics`, `seq` |
| server | `metric_delta` | `query`, `delta` (`changed`, `removed`), `seq`, `base_seq` |
| server | `metrics_unchanged` | `queries`, or `all_steady` for clients that support it |
| server | `error` | `error`, `query` |

Every server message carries `timestamp`. A metric is `{"metric", "value",
"timestamp"}`. A client holding a sequence other than `base_seq` must discard the
delta and send `resync`. A client may hold 2048 subscriptions.

### Static UI

`/` serves the browser UI when its assets are present.

## Poller control API

Routes are registered in `run` in `cmd/go-netmon/main.go`. Device handlers are
methods of `PollerControlHandler` in `internal/api/poller_control.go`, and
`DashboardHandler` is in `cmd/go-netmon/dashboard_handler.go`.

| Method and path | Success | Errors | Source | Handler |
|---|---|---|---|---|
| any `/health` | 200 `{"status", "version"}` | none | constant | inline in `main.go` |
| `GET /api/poller/devices` | 200 `{"devices", "count"}` | none | memory | `HandleListDevices` |
| `POST /api/poller/devices` | 201 | 400, 409, 500 | memory | `HandleRegisterDevice` |
| `PUT /api/poller/devices/{name}` | 200 | 400, 500 | memory | `HandleUpdateDevice` |
| `DELETE /api/poller/devices/{name}` | 200 `{"message", "device"}` | 400, 404 | memory | `HandleRemoveDevice` |
| `GET /api/poller/devices/{name}/status` | 200 DeviceStatus | 404 | memory | `HandleGetDeviceStatus` |
| any `/api/devices` | 200 `{"devices": <count>}` | none | configuration file | inline in `main.go` |
| any `/api/oid-learner/tables` | 200 `{"tables", "stats"}` | none | memory | inline in `main.go` |
| `POST /api/dashboards/generate` | 200 `{"success", "dashboards", "output_dir", "duration"}` | 405, 500 | MIB storage; writes files | `DashboardHandler.HandleGenerate` |
| any `/api/dashboards/list` | 200 `{"modules", "count"}` | 500 | MIB storage | `DashboardHandler.HandleList` |

No poller endpoint contacts a device during the request. `/api/devices` returns
only the number of enabled devices in the configuration file.

Registration body:

| Field | Notes |
|---|---|
| `name`, `address` | Required |
| `snmp_version` | `1`, `2c` or `3` |
| `community` | Required for `1` and `2c` |
| `username` | Required for `3` |
| `auth_protocol`, `auth_password`, `priv_protocol`, `priv_password` | SNMPv3 |
| `poll_interval` | Seconds, 0 or more. `0` uses the poller's default |
| `profile` | Default `default` |
| `modules`, `module_filters` | MIB modules to poll, and filters keyed by module |
| `enabled`, `tags` | `enabled` does not stop registration: the device is polled either way |

- **POST** and **PUT** answer `400` for a version or protocol the build refuses.
- **POST** answers `409` for a name already being polled. The web UI treats that
  as success.
- **PUT** replaces the device. It adds a device that was not held. The name in the
  body may be omitted; if present it must match the path. If the new definition
  cannot be used, the running device stays as it was.
- **DELETE** answers `400` for an empty name. The web UI treats `404` as success.
- Registrations are held in memory only.

A device in the list, `POST` and `PUT` answers has `name`, `address`,
`snmp_version`, `poll_interval`, `enabled`, `profile`, `modules`?, `tags`? and
`status`?. Only the list fills `status`, and there `enabled` says whether the
device is being polled.

### DeviceStatus

| Field | Type | Notes |
|---|---|---|
| `name` | string | |
| `connected` | boolean | |
| `last_poll_time` | timestamp | Zero time when never polled |
| `last_poll_success` | boolean | |
| `last_error` | string | Omitted when empty |
| `metrics_collected` | integer | |
| `poll_interval` | string | Go duration |
| `tags` | object | Omitted when empty |
| `unreachable` | boolean | The device answered nothing |
| `consecutive_failures` | integer | Omitted when zero |
| `next_poll_time` | timestamp | Omitted until the first poll is recorded |

### Metrics listener

A separate listener, `0.0.0.0:9100` by default, serves Prometheus metrics on
every path (`metricsServer` in `cmd/go-netmon/main.go`).
