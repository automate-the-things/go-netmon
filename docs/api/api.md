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

**Time limits.** The web UI server's read and write timeouts are 15 s
(`internal/webui/api/server.go:499`). Configuration import extends its own
deadline to 10 minutes. SNMP walk extends its own to 55 seconds: see [SNMP](#snmp-test-and-walk).

## Management API

Routes are registered in `internal/webui/api/server.go`. The Route column gives
the line there. The Handler column is relative to `internal/webui/api/`.

### Devices

| Method and path | Success | Errors | Source | Route | Handler |
|---|---|---|---|---|---|
| `GET /api/devices` | 200 `{"devices": [Device]}` | 500 | storage | 342 | `device.go:18` |
| `POST /api/devices` | 201 Device | 400, 500 | storage, then poller | 343 | `device.go:31` |
| `GET /api/devices/{id}` | 200 Device | 400, 404 | storage | 344 | `device.go:67` |
| `PUT /api/devices/{id}` | 200 Device | 400, 500 | storage, then poller | 345 | `device.go:85` |
| `DELETE /api/devices/{id}` | 204 | 400, 500, 503 | poller, then storage | 346 | `device.go:153` |

Device:

| Field | Type | Notes |
|---|---|---|
| `id` | integer | Assigned by the server |
| `name` | string | Required, unique |
| `address` | string | Required. Host or IP |
| `snmp_version` | string | Required. `v1`, `v2c` or `v3`. Any other value is stored as sent. A FIPS build refuses `v1` and `v2c` |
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
  interval, or a version or protocol the build refuses, and `500` for a name already in use. The device is stored even when the
  poller cannot be reached; that failure is logged and is not in the response.
- **Get** answers `400` when the ID is too large.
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

| Method and path | Success | Errors | Source | Route | Handler |
|---|---|---|---|---|---|
| `GET /api/devices/{id}/status` | 200 DeviceStatus | 400, 404, 500, 503 | poller state | 351 | `device_status.go:70` |
| `GET /api/devices/status/{name}` | 200 DeviceStatus | 404, 503 | poller state | 353 | `device_status.go:103` |
| `GET /api/devices/status` | 200 fleet status | 400, 500 | storage and poller state | 352 | `fleet_status.go:185` |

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

| Method and path | Success | Errors | Source | Route | Handler |
|---|---|---|---|---|---|
| `POST /api/devices/{id}/test-snmp` | 200 test result | 400, 404, 500, 502, 504 | live SNMP | 356 | `snmp_tester.go:91` |
| `POST /api/snmp/test` | 200 test result | 400, 502, 504 | live SNMP | 357 | `snmp_tester.go:120` |
| `GET /api/devices/{id}/walk?oid=&limit=` | 200 walk result | 400, 404, 500, 502, 504 | live SNMP | 360 | `snmp_walk.go:84` |
| `POST /api/snmp/walk` | 200 walk result | 400, 502, 504 | live SNMP | 361 | `snmp_walk.go:115` |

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
The default limit is 500 and values above 20000 are clamped to 20000. In the
query of the `GET` route, a `limit` that is not a positive whole number answers
`400`. A walk may
take 50 s (`internal/webui/api/timeouts.go:69`). A longer one is stopped and answers
`504` with `timed_out: true`. Narrow the root or the limit for a slow device.

### Device MIBs

| Method and path | Success | Errors | Source | Route | Handler |
|---|---|---|---|---|---|
| `GET /api/devices/{id}/mibs` | 200 `{"direct_mibs", "all_mibs"}` | 400, 500 | storage | 364 | `device.go:202` |
| `POST /api/devices/{id}/mibs` | 200 assignment result | 400, 500 | storage, poller state, live Prometheus | 365 | `device.go:229` |
| `DELETE /api/devices/{id}/mibs/{mibId}` | 204 | 400, 500 | storage, then poller | 366 | `device.go:322` |
| `GET /api/devices/{id}/mibs/{mibId}/assignment` | 200 Assignment | 400, 404, 500 | storage | 367 | `assignment.go:233` |
| `PUT /api/devices/{id}/mibs/{mibId}/assignment` | 200 Assignment | 400, 404, 500 | storage, then poller | 368 | `assignment.go:250` |
| `GET /api/devices/{id}/mibs/{mibId}/estimate` | 200 estimate | 400, 404, 500 | storage, poller state, live Prometheus | 369 | `mib_cost.go:359` |
| `GET /api/devices/{id}/mibs/{mibId}/objects` | 200 object plan | 400, 404, 500 | storage, poller state, live Prometheus | 370 | `mib_objects.go:278` |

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

| Method and path | Success | Errors | Source | Route | Handler |
|---|---|---|---|---|---|
| `GET /api/devices/{id}/profiles` | 200 `{"profiles": [Profile]}` | 400, 500 | storage | 373 | `device.go:339` |
| `POST /api/devices/{deviceId}/profiles/{profileId}` | 204 | 400, 500 | storage, then poller | 374 | `device.go:327` |
| `DELETE /api/devices/{deviceId}/profiles/{profileId}` | 204 | 400, 500 | storage, then poller | 375 | `device.go:333` |

### Profiles

| Method and path | Success | Errors | Source | Route | Handler |
|---|---|---|---|---|---|
| `GET /api/profiles` | 200 `{"profiles": [Profile]}` | 500 | storage | 378 | `profile.go:15` |
| `POST /api/profiles` | 201 Profile | 400, 500 | storage | 379 | `profile.go:28` |
| `GET /api/profiles/{id}` | 200 Profile | 400, 404 | storage | 380 | `profile.go:50` |
| `PUT /api/profiles/{id}` | 200 Profile | 400, 500 | storage | 381 | `profile.go:68` |
| `DELETE /api/profiles/{id}` | 204 | 400, 500 | storage, then poller | 382 | `profile.go:99` |
| `GET /api/profiles/{id}/mibs` | 200 `{"mibs"}` | 400, 500 | storage | 385 | `profile.go:130` |
| `POST /api/profiles/{id}/mibs` | 204 | 400, 500 | storage, then poller | 386 | `profile.go:161` |
| `DELETE /api/profiles/{id}/mibs/{mibId}` | 204 | 400, 500 | storage, then poller | 387 | `profile.go:193` |
| `GET /api/profiles/{id}/mibs/{mibId}/assignment` | 200 Assignment | 400, 404, 500 | storage | 388 | `assignment.go:272` |
| `PUT /api/profiles/{id}/mibs/{mibId}/assignment` | 200 Assignment | 400, 404, 500 | storage, then poller | 389 | `assignment.go:289` |
| `GET /api/profiles/{id}/devices` | 200 `{"devices"}` | 400, 500 | storage | 390 | `profile.go:227` |

- Profile: `{"id", "name", "description", "created_at"}`. Names are unique. A
  duplicate name, and an unknown ID on update or delete, answer `500`.
- `POST .../mibs` takes `{"mib_id"}`.
- Adding or removing a profile's MIB, changing its assignment and deleting a
  profile push the new module list to the poller for every device with the
  profile. A push failure is only logged. Updating the profile itself pushes
  nothing.
- The devices listing returns stored records, without `effective_poll_interval` or `warnings`.

### MIBs

| Method and path | Success | Errors | Source | Route | Handler |
|---|---|---|---|---|---|
| `POST /api/mibs/import` | 201, or 200 when replaced | 400, 409, 500 | storage; live Prometheus in the background, to refresh the metric catalog | 396 | `mib_import.go:146` |
| `GET /api/mibs` | 200 `{"mibs", "page"?}` | 400, 500 | storage; live Prometheus and poller state with `filter=available` | 397 | `mib_handler.go:24` |
| `GET /api/mibs/{id}` | 200 MIB with objects | 400, 404 | storage | 400 | `mib_handler.go:71` |
| `DELETE /api/mibs/{id}` | 204 | 400, 500 | storage | 401 | `mib_handler.go:128` |
| `PUT /api/mibs/{id}/tags` | 200 `{"mib", "message"}` | 400, 500 | storage | 402 | `mib_import.go:516` |
| `GET /api/mibs/{id}/tables` | 200 `{"tables"}` | 400, 404, 500 | storage | 403 | `mib_handler.go:155` |
| `GET /api/mibs/{id}/dashboard?device=` | 200 Dashboard | 400, 404 | storage, live Prometheus | 404 | `mib_handler.go:289` |
| `GET /api/mibs/{name}` | 200 module detail | 404 | storage | 407 | `server.go:608` |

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

| Method and path | Success | Errors | Source | Route | Handler |
|---|---|---|---|---|---|
| `POST /api/dashboards/generate` | 200 Dashboard | 400, 404 | storage, live Prometheus | 410 | `dashboard_gen.go:123` |
| `GET /api/devices/{id}/dashboard` | 200 Dashboard | 400, 404, 500 | storage, live Prometheus | 411 | `dashboard_gen.go:166` |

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

| Method and path | Success | Errors | Source | Route | Handler |
|---|---|---|---|---|---|
| `POST /api/metrics/query` | 200 series array | 400, 500 | live Prometheus | 414 | `metrics.go:121` |
| `POST /api/metrics/instant` | 200 `{"metrics"}` | 400, 500 | live Prometheus | 415 | `server.go:694` |
| `POST /api/metrics/system-info` | 200 `{"device", "timestamp", "values"}` | 400, 500 | live Prometheus | 416 | `metrics.go:46` |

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

| Method and path | Success | Errors | Source | Route | Handler |
|---|---|---|---|---|---|
| `GET /api/alarms` | 200 | none | memory | 393 | `alarms.go:52` |
| `GET /api/learned-tables` | 200 `{"tables", "stats"}` | 500, 502 | poller state | 419 | `server.go:814` |

Alarms: `{"alarms": [{"id", "rule", "severity", "summary"?, "description"?,
"device"?, "labels"?, "value", "since"}], "count", "configured", "unevaluated"?}`.

Learned tables: when the web UI has no poller address, the answer is `200` with
empty `tables` and the reason in `stats.message`.

### Configuration

| Method and path | Success | Errors | Source | Route | Handler |
|---|---|---|---|---|---|
| `GET /api/config/export` | 200 attachment | 400, 500 | storage | 338 | `config.go:63` |
| `POST /api/config/import` | 200 import report | 400, 409, 500 | storage, then poller when applied; live Prometheus in the background, to refresh the metric catalog | 339 | `config.go:145` |
| `GET /api/poller/config` | 200 poller configuration | 500 | storage | 334 | `poller_config.go:69` |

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

`GET /ws` (`internal/webui/api/websocket.go:29`) streams instant query results.
Source: live Prometheus, once per round. A round runs every
`webui.stream_interval` seconds, default 5. Any origin is accepted. A FIPS build
answers `501` with `{"error", "reason", "alternative"}`
(`internal/webui/api/websocket_fips.go:14`).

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

Routes are registered in `cmd/go-netmon/main.go`. The Route column gives the line
there. Device handlers are in `internal/api/poller_control.go`.

| Method and path | Success | Errors | Source | Route | Handler |
|---|---|---|---|---|---|
| any `/health` | 200 `{"status", "version"}` | none | constant | 311 | inline |
| `GET /api/poller/devices` | 200 `{"devices", "count"}` | none | memory | 323 | line 222 |
| `POST /api/poller/devices` | 201 | 400, 409, 500 | memory | 323 | line 87 |
| `PUT /api/poller/devices/{name}` | 200 | 400, 500 | memory | 335 | line 136 |
| `DELETE /api/poller/devices/{name}` | 200 `{"message", "device"}` | 400, 404 | memory | 335 | line 189 |
| `GET /api/poller/devices/{name}/status` | 200 DeviceStatus | 404 | memory | 335 | line 259 |
| any `/api/devices` | 200 `{"devices": <count>}` | none | configuration file | 358 | inline |
| any `/api/oid-learner/tables` | 200 `{"tables", "stats"}` | none | memory | 365 | inline |
| `POST /api/dashboards/generate` | 200 `{"success", "dashboards", "output_dir", "duration"}` | 405, 500 | MIB storage; writes files | 319 | `cmd/go-netmon/dashboard_handler.go:32` |
| any `/api/dashboards/list` | 200 `{"modules", "count"}` | 500 | MIB storage | 320 | `cmd/go-netmon/dashboard_handler.go:100` |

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
every path (`cmd/go-netmon/main.go:285`).
