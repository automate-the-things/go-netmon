# Configuration export and import — engineering contract

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

## Code

| Path | Role |
|---|---|
| `internal/webui/storage/config.go` | The document type and the export |
| `internal/webui/storage/config_validate.go` | Document validation |
| `internal/webui/storage/config_plan.go` | The diff between document and store |
| `internal/webui/storage/config_apply.go` | The single-batch replace |
| `internal/webui/api/config_bundle.go` | Archive reader and writer, size limits |
| `internal/webui/api/config_service.go` | Order of an import, safety export, poller push |
| `internal/webui/api/config.go` | HTTP handlers and error mapping |
| `internal/cli/config.go`, `pkg/client/config.go` | CLI and SDK |

## The document

```json
{
  "schema_version": 1,
  "exported_at": "2026-01-01T00:00:00Z",
  "mibs": [
    {"name": "IF-MIB", "file": "mibs/IF-MIB.txt", "sha256": "<hex>", "tags": ["interfaces"]}
  ],
  "profiles": [
    {"name": "core", "mibs": [{"module": "IF-MIB", "enabled": true, "include_names": ["^ifIn.*"]}]}
  ],
  "devices": [
    {"name": "core-01", "address": "192.0.2.10", "port": 161, "snmp_version": "2c",
     "community": "public", "poll_interval": 45, "profiles": ["core"]}
  ]
}
```

| Field | Meaning |
|---|---|
| `schema_version` | `1`. Any other value is refused whole. |
| `exported_at` | Ignored on import and in comparisons. |
| `mibs[]` | Modules the document lists. An import adds or refreshes them and deletes none. |
| `mibs[].file`, `mibs[].sha256` | Set when the archive carries the source. |
| `mibs[].tags` | Applied to a newly imported module. An existing module keeps its own. |
| `devices[].port` | Omitted or `0` means `161`. |
| `devices[].snmp_version` | Case and surrounding space are ignored. An import stores the lower-case form. |
| `devices[].poll_interval` | Seconds, at least 1. Absent means the poller's global default. |
| `devices[].enabled` | `false` stops polling the device. Absent means polled. |
| `devices[].profiles` | Profile names, each defined in the same document. |
| `devices[].mibs`, `profiles[].mibs` | Assignments. `enabled: false` keeps the assignment and stops polling it. |
| `include_oids`, `include_names`, `exclude_oids`, `exclude_names` | Go regular expressions. Excludes win. |
| `max_oids` | Cap on the objects an assignment contributes. `0` is no cap. |

## Validation order

| Check | Error type |
|---|---|
| Schema version | `ConfigSchemaError` |
| Names non-empty and unique, address set, port 0–65535, SNMP version one of `1`, `2c`, `3`, `v1`, `v2c`, `v3`, poll interval at least 1, filters compile, `max_oids` not negative, no module assigned twice, profiles defined | `ConfigValidationError`, listing every problem |
| Sources present and matching their SHA-256 | `BundleEntryError`, `BundleChecksumError` |
| Every assigned module is in the archive or on the target | `ConfigMIBMissingError`, naming every one |

A module in `mibs[]` that nothing assigns and the target lacks is not an error.

## Limits and deadlines

| Limit | Value |
|---|---|
| Upload, compressed | 64 MB |
| Unpacked | 256 MB |
| Files in the archive | 8192 |
| One file | 10 MB |
| Server deadline for an import request | 10 minutes |
| CLI deadline | 15 minutes, unless `--timeout` is given |
| Each push to the poller | 5 seconds |

## Safety export

An apply first writes the current configuration to
`<directory of the -db file>/config-backups/pre-import-<UTC timestamp>.tar.gz`,
mode 0600. With the shipped `docker-compose.yml` that is
`/app/data/webui/config-backups/`, inside the `webui-data` volume. Nothing prunes
these files. `api.Config.ConfigBackupDir` overrides the directory for an embedder.

## Known gaps

- SNMPv3 credentials are not in the document. A v3 device that is new to the store
  arrives without them, and the plan does not say so.
- The SDK's `client.ConfigDevice` has no `enabled` field. A round trip through
  `ExportConfig` and `ImportConfig` re-enables a disabled device. Use the
  `ExportConfigBundle` and `ImportConfigBundle` bytes instead.

## Tests

`internal/webui/storage/config_test.go`, `internal/webui/api/config_test.go`,
`internal/cli/config_test.go` and `pkg/client/config_test.go`.
