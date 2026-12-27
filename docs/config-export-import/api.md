# Configuration export and import — API

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

Both routes are on the web UI server.

## `GET /api/config/export`

| Parameter | Values | Default |
|---|---|---|
| `format` | `bundle`, `json` | `bundle` |
| `mibs` | `all`, `referenced` | `all` |

`200` returns the archive as `application/gzip`, or `config.json` as
`application/json`, with a `Content-Disposition` file name. An unknown parameter
value is `400` with `kind: "bundle"`.

`X-Netmon-Missing-MIB-Sources` is a comma-separated list of modules whose source
file could not be read. The export still succeeds. Those modules carry no `file`,
and an import on an instance that lacks an assigned one fails.

## `POST /api/config/import`

| Parameter | Values | Default |
|---|---|---|
| `apply` | `true`, `false` | `false`, a dry run |

The body is an archive or a bare `config.json`, sent raw or as
`multipart/form-data` in a field named `file`. The first bytes decide the format:
a gzip magic number means an archive.

```bash
curl --data-binary @netmon-config.tar.gz -H 'Content-Type: application/gzip' \
  'http://netmon.example.com:8082/api/config/import'
```

### Report

`200` returns the plan, or the result of the apply, in one shape.

| Field | Meaning |
|---|---|
| `applied` | `true` after an apply |
| `changed` | `false` when the instance already matches |
| `counts` | `devices_*` and `profiles_*` `created`, `updated`, `deleted`; `mibs_imported`, `mibs_refreshed`, `mibs_present` |
| `mibs[]` | `module`, `file`, and `action`: `import`, `refresh` or `present` |
| `profiles[]`, `devices[]` | `action` (`delete`, `update` or `create`, in that order), `name`, `id`, `fields[]` with `field`, `from`, `to` and `redacted` on an update, `detail` on a create or delete |
| `safety_export` | Path of the safety export, on an apply only |

The plan names a community that changes and does not show it: the entry in
`fields[]` has `redacted` set to `true` and empty `from` and `to`. `redacted` is
absent from every other entry. The CLI and the web UI show a redacted field as
`changed`.

The plan does not show SNMPv3 credentials: the document holds none, an apply keeps the stored ones of a device
that stays on SNMPv3, and a new SNMPv3 device arrives without them.

### Errors

Errors are JSON with `kind` and `message`, plus the details named below. Switch on
`kind`.

| Status | `kind` | Cause |
|---|---|---|
| 400 | `bundle` | Unreadable archive or document, bad layout, size limit, checksum mismatch, bad parameter |
| 400 | `schema` | Unsupported `schema_version`. Sets `schema_version` and `supported_schema_version`. |
| 400 | `validation` | Invalid fields. `problems[]` lists `scope`, `subject`, `field`, `value` and `reason`. |
| 400 | `mib_import` | A carried source does not parse. The configuration is unchanged. Apply only. |
| 409 | `missing_mibs` | An assigned module is neither carried nor on the target. `missing_modules[]` names them. |
| 500 | `safety_export` | The current configuration could not be saved. Nothing changed. Apply only. |
| 500 | `storage` | The record store failed, or the server has no MIB parser |

A dry run does not parse the carried MIB sources, so an apply can still fail with
`mib_import`.

## Go SDK

```go
api, err := client.New("http://netmon.example.com:8082")
bundle, err := api.ExportConfigBundle(ctx, client.ConfigExportOptions{})
plan, err := api.ImportConfigBundle(ctx, bundle, client.ConfigImportOptions{})
report, err := api.ImportConfigBundle(ctx, bundle, client.ConfigImportOptions{Apply: true})
```

A refusal is a `*client.ConfigDocumentError` with `Problems` and
`MissingModules`. `ExportConfig` and `ImportConfig` use a typed document that
lacks `devices[].enabled`; use the bundle calls to copy a configuration.
