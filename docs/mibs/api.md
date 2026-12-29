# MIBs — API

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

The web UI service serves these endpoints under `/api`. They need no
authentication. Errors are plain text. A malformed ID or query parameter is
`400`.

| Method and path | Purpose |
|---|---|
| `GET /api/mibs` | List imported modules |
| `POST /api/mibs/import` | Import or refresh a module |
| `GET /api/mibs/{id}` | One module and its objects |
| `DELETE /api/mibs/{id}` | Delete a module and its assignments |
| `PUT /api/mibs/{id}/tags` | Replace a module's tags |
| `GET /api/mibs/{id}/tables` | A module's tables and pollable columns |
| `GET /api/mibs/{id}/dashboard` | A dashboard for one device |
| `GET /api/mibs/{name}` | Legacy lookup by module name |

The endpoints that assign a module to a device or a profile, set its filters,
estimate its series and show its polling plan are in the
[HTTP API reference](../api/api.md#device-mibs).

## Paging

`GET /api/mibs` and `GET /api/mibs/{id}` accept `search`, `limit` and `offset`.
`limit` and `offset` are non-negative whole numbers; a `limit` of 0 means no
limit. An `offset` above 0 that is not below `matched` is `400`. A request with
`search`, `limit`, `offset`, `tag` or `pollable` also gets a `page` object:

| Field | Meaning |
|---|---|
| `total` | Records before narrowing. `filter=available` is applied first |
| `matched` | Records the query selected, before `offset` and `limit` |
| `count` | Records in this response |
| `offset`, `limit` | The values from the request |

## GET /api/mibs

| Parameter | Meaning |
|---|---|
| `search` | Matches name, description or tags, ignoring case |
| `tag` | Only modules with this tag, ignoring case |
| `filter=available` | Only modules that have data |
| `device` | With `filter=available`, only data from this device |

`200` returns `{"mibs": [...]}`, plus `page` as described above.
`filter=available` alone gives no `page`. Each record has:

| Field | Meaning |
|---|---|
| `id` | Record ID |
| `name` | Declared module name |
| `file_path` | The module's file in the upload directory, or empty |
| `description` | Module description |
| `object_count` | Objects stored |
| `tags` | Omitted when empty |
| `imported_at` | First import |
| `refreshed_at` | Last refresh in place, omitted until the first |

`500` is a storage failure.

## POST /api/mibs/import

A multipart form of at most 10 MB.

| Field | Required | Meaning |
|---|---|---|
| `file` | yes | The MIB file |
| `tags` | no | Comma-separated tags, applied to a new module only |
| `replace` | no | Boolean, as a query parameter or form field; the query parameter wins. Refreshes a module that is already imported. Default false |

```bash
curl -F file=@ACME-MIB.my -F tags=acme \
  'http://netmon.example.com:8080/api/mibs/import?replace=true'
```

`201` is a new module and `200` a refreshed one:

```json
{
  "mib": {"id": 7, "name": "ACME-MIB", "object_count": 42},
  "replaced": false,
  "unresolved": 0,
  "unresolved_imports": ["ACME-TC-MIB"],
  "untyped": ["acmeStatus"],
  "message": "Successfully imported MIB ACME-MIB with 42 objects"
}
```

The `mib` object is a full record, shortened here.

| Field | Meaning |
|---|---|
| `unresolved` | Objects discarded because they had no OID |
| `unresolved_imports` | Imported modules that could not be loaded |
| `untyped` | Objects kept without a type |

**A module with unresolved IMPORTS is imported and returns `201` or `200`.**
Read these three fields to tell a degraded module from a complete one. Both
arrays are empty for a complete module.

The record is named for the module the file declares, not for the file. A refresh
keeps the ID, tags and assignments, and drops objects the file no longer
defines. It reads the uploaded file, and reads the modules it imports again from
their stored files.

| Status | Cause |
|---|---|
| `400` | Form too large or invalid, no `file`, unusable file name, invalid `replace`, or a file that cannot be loaded as a MIB |
| `409` | The module is already imported and `replace` is not set |
| `500` | The module could not be parsed after loading, or a storage, loader or refresh failure |

An upload that is not imported is rolled back: a file it overwrote is restored,
and otherwise the uploaded file is removed. If that fails, it is only logged.

- **The file does not parse, or `409`:** the stored module's record and objects
  are not changed.
- **A refresh needs a module that cannot be loaded any more:** `500`, if stored
  objects would lose their OID or type by it. The response names the missing
  modules, and the stored module's record and objects are not changed. Import the
  missing modules again first.
- **A new module cannot be stored:** `500`, and no record is created.
- **A refresh fails while its objects or its record are stored:** `500`. The
  record is kept, and the module's objects are loaded again from the file the
  record names.
- **That file is missing or declares another module:** the objects are not loaded
  again and stay as the failed refresh left them. The `500` response says that
  they could not be reloaded, and the cause is logged.

A new module whose objects cannot be written to the catalog still returns `201`;
the failure is only logged.

## GET /api/mibs/{id}

Parameters are the paging parameters and `pollable`, a boolean that keeps only
pollable objects. `search` matches an object's name, OID or description.

`200` returns `id`, `name`, `file_path`, `description`, `object_count`,
`imported_at` and `objects`, plus `page` as described above. If the objects
cannot be read, the stored record is returned without them. `404` is an unknown
ID and `500` a storage failure.

Each object has `oid`, `name`, `type`, `description` and `pollable`. These are
present only when set: `unit`, `access`, `status`, `display_hint`,
`enum_values`, `is_scalar`, `is_column`, `is_table`, `is_index`, `table_oid`, and
`index`, the INDEX columns of a table entry in order.

## DELETE /api/mibs/{id}

Deletes the record and removes the module from every device and profile. `204` on
success. An unknown ID is `404`. The uploaded file and the module's parsed
objects in the catalog are kept.

## PUT /api/mibs/{id}/tags

The body `{"tags": ["core", "cisco"]}` replaces all tags. `200` returns `mib` and
`message`. `400` is an invalid body, `404` an unknown ID and `500` a storage
failure.

## GET /api/mibs/{id}/tables

`200` returns `{"tables": [...]}`. Each table has `table_oid`, `table_name`,
`entry_oid`, `entry_name`, `columns` and, when known, `index_column`.

Tables are inferred from the shape of the OIDs, not read from the parsed
`TableInfo`: an OID with at least ten sub-identifiers whose parent ends in `.1`
is taken as a column. `index_column` is the name of column 1, whatever the INDEX
clause says. Only pollable columns are listed, and a table with none is omitted.
Tables and their columns are in OID order. `404` is an unknown ID and `500` a
storage failure.

## GET /api/mibs/{id}/dashboard

`device` is required and names the device; without it the status is `400`. `404`
is an unknown module or device. An unknown module is reported first. `500` is
a storage failure. See
[../dashboard-generation/cli.md](../dashboard-generation/cli.md).

## GET /api/mibs/{name}

Returns `name`, `description` and `objects` for a module name. `404` is an
unknown name and `500` a storage failure. Use `GET /api/mibs/{id}` in new clients.
