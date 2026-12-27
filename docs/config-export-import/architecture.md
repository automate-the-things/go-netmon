# Configuration export and import — architecture

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

An export is one archive holding an instance's logical configuration. An import
makes an instance match an archive. The web UI does both; the CLI and the Go SDK
are clients of its API.

## What the archive covers

| Carried | Not carried |
|---|---|
| Devices: name, address, port, SNMP version, community, poll interval, enabled flag | **SNMPv3 credentials**: user name, protocols and passwords |
| Profiles: name and description | Metric history |
| Device-to-profile, device-to-MIB and profile-to-MIB assignments | The parsed MIB catalog, which is rebuilt from the sources |
| Every per-assignment rule: `enabled`, include and exclude filters, `max_oids` | Grafana dashboards, which are generated |
| The MIB source files the document lists | `config.yaml` and `prometheus.yml` |

**An import keeps stored SNMPv3 credentials.** The document has no field for them,
so an import carries them over from the stored device of the same name. A v3
device that is new to the store arrives without them. A device that the document
moves from v3 to v1 or v2c loses them, as it does when it is edited in the web UI.
The plan shows neither case, and the safety export does not hold them. See
[after an import](user.md#after-an-import-snmpv3-credentials-of-new-devices).

An export holds SNMP community strings in clear text. The CLI writes it mode
0600.

## Archive layout

```
netmon-config-<UTC timestamp>.tar.gz
├── config.json          the configuration document
└── mibs/                the MIB source files config.json names
```

- `config.json` is the reviewable part. Its records are sorted by name, so two
  exports of the same configuration differ only in `exported_at`. An empty list
  inside a record is omitted.
- `config.json` records the file and the SHA-256 of each source. An import detects
  a damaged or swapped file before it changes anything.
- Record IDs and creation times are not carried. Everything is keyed by name. An
  import keeps the ID and creation time of a record whose name it already has.
- Each source is found at export time, by the module's file name, in the server's
  current MIB directory. The path stored in the catalog only supplies a file name.
- A source that cannot be read does not fail the export. Its module is listed
  without a file, and the web UI log names it.

## Design decisions

- **Sources, not the parsed catalog.** The catalog is what one build's parser made
  of the files. Carrying the sources lets the target's own parser rebuild it.
- **Replace, not merge.** A device, profile or assignment the document omits is
  deleted. The instance ends up matching the file.
- **MIB modules are only added or refreshed, never deleted.** A module nothing
  references polls nothing.
- **Dry run by default.** The plan compares the document with the stored
  configuration. Nothing is written without explicit confirmation.
- **A missing module fails the import.** It is named, never dropped silently.

## Order of an apply

1. Validate the document, the checksums and the referenced modules. Compute the
   plan. Nothing is written.
2. Save the current configuration as a safety export. A failure stops the import.
3. Import the MIB sources, one module at a time.
4. Replace the configuration in one store batch.
5. Remove the deleted devices from the poller, then push every stored device to it.

Step 4 is atomic: all of it lands or none does. It writes nothing when the plan is
empty. The other steps run even then.

Step 3 is not atomic. If a module fails to parse, the import stops before step 4,
the configuration is unchanged, and modules already imported stay in the catalog.

Step 5 is best effort. The configuration is already durable, but a failed push is
only logged. The poller reads the configuration again only
[when it starts](../startup-sync/engineering.md), and only with `WEBUI_URL` set.

- To repair a missed push, save the device again, apply the same import again or
  restart the poller.
- A deleted device whose removal failed is polled until the poller restarts.

## Compared with a backup

| | Export and import | [Backup and restore](../backup-restore/user.md) |
|---|---|---|
| Content | Logical configuration and MIB sources | Whole Docker volumes and config files |
| Metric history | No | Yes |
| Downtime | None | The stack is stopped for the copy |
| Readable | Yes | No |
| SNMPv3 credentials | No | Yes |
| Partial restore | No | Yes, per component |

Use an export to move or review a configuration. Use a backup to recover a whole
deployment.
