# Configuration export and import — architecture

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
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

**An import erases stored SNMPv3 credentials.** The document has no field for
them, and an import rewrites every device it names from the document. A v3 device
that existed before the import loses its user name and passwords. The plan does
not show this, and the safety export does not hold them. See
[after an import](user.md#after-an-import-re-enter-snmpv3-credentials).

An export holds SNMP community strings in clear text. The CLI writes it mode
0600.

## Archive layout

```
netmon-config-<UTC timestamp>.tar.gz
├── config.json          the configuration document
└── mibs/                the MIB source files config.json names
```

- `config.json` is the reviewable part. Arrays are sorted by name and empty lists
  are omitted, so two exports of the same configuration differ only in
  `exported_at`.
- `config.json` records the file and the SHA-256 of each source. An import detects
  a damaged or swapped file before it changes anything.
- Record IDs and creation times are not carried. Everything is keyed by name. An
  import keeps the ID and creation time of a record whose name it already has.
- Each source is found at export time, by the module's file name, in the server's
  current MIB directory. The path stored in the catalog only supplies a file name.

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
5. Push every device to the poller.

Step 4 is atomic: all of it lands or none does. It writes nothing when the plan is
empty. Step 3 is not. If a module fails
to parse, the import stops before step 4, the configuration is unchanged, and
modules already imported stay in the catalog.

Step 5 is best effort. The configuration is already durable, but a failed push is
only logged. The poller reads the configuration again only
[when it starts](../startup-sync/engineering.md). To repair a missed push, save the
device again or restart the poller. A deleted device whose removal failed is polled
until the poller restarts.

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
