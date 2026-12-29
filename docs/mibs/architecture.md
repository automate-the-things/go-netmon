# MIBs — Architecture

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

go-netmon turns MIB files into stored object metadata. The poller uses that
metadata to decide what to ask a device for, the exporter to name and label the
samples, and the web UI and CLI to browse modules and render values.

Contracts are in [engineering.md](engineering.md), the HTTP endpoints in
[api.md](api.md), the command-line tools in [cli.md](cli.md) and the operator's
tasks in [user.md](user.md).

## Components

| Package | Role |
|---------|------|
| `internal/mib` | Shared data model (`OIDMetadata`, `ModuleInfo`, `TableInfo`) and `FormatValue` |
| `internal/mib/parser` | gosmi wrapper: reads MIB files, produces `OIDMetadata`, `TableInfo` and a `ParseReport` |
| `internal/mib/storage` | PebbleDB store of parsed metadata |
| `internal/mib/loader` | Parses modules and writes them to storage; decides when a parse is needed |
| `internal/mib/selector` | Chooses which stored objects a device polls |
| `internal/mib/profiles` | Built-in profiles, converted to a selector request |
| `internal/mib/search` | Search matching shared by the API and the CLI |
| `internal/mib/importer` | Support-list parsing and MIB download for `mib-importer` |

```
MIB files (mibs/standard, mibs/cisco, mibs/vendor, per-device dirs, uploads)
        │
        ▼
   parser (gosmi)  ──►  loader  ──►  storage (PebbleDB)
                                          ▲   │
        poller ───── selector / profiles ─┘   │
        web UI ───── API handlers ────────────┤
        exporter ─── metric names and labels ─┘
```

## Pipeline

1. **Read.** gosmi loads the module and resolves its IMPORTS through the
   configured search paths. The `SMIPATH` environment variable is ignored.
2. **Parse.** Each node becomes an `OIDMetadata`. An object with no OID is
   discarded and counted. Missing imports and untyped objects are recorded in
   the `ParseReport`.
3. **Store.** The module is parsed completely before the stored copy is
   replaced, so a failed reload changes nothing.
4. **Query.** By OID, by name, by OID subtree or by module.

## Two catalogs

Each service keeps its own catalog of parsed metadata. Pebble admits one writer
per directory, and the poller holds the lock on its store for the life of the
process, so one store cannot serve both.

| Service | Catalog | MIB files |
|---|---|---|
| Poller | `mib.storage_path` | `mib.paths`, plus the uploaded-MIB directory |
| Web UI | `-mib-catalog` | the same config paths, plus `<-mib-storage>/uploaded`, `/app/mibs/standard` and `/usr/share/snmp/mibs` |

- `-mib-catalog` always overrides `mib.storage_path`, even when the web UI reads
  the poller's config file. That file names the poller's store.
- In a container, the web UI catalog must be on a mounted volume, and outside
  the poller's store directory.
- The MIB files are shared. In the Compose deployment the web UI writes uploads
  to `/app/data/mibs/uploaded`, which the poller sees as `/app/data/uploaded`.
- A lost web UI catalog is rebuilt at startup from the MIB records in `-db`.
  A module whose file name differs from its module name is not rebuilt.

## On-demand loading

The web UI sends the poller only the **names** of a device's modules. A name the
poller's catalog does not hold selects nothing. `mib.auto_load` is therefore a
bootstrap list, not a limit. Those modules load at startup. Each imported module
loads when the poller first applies the web UI's configuration, and a device's
modules load when the device is added.

`Poller.hydrateModules` runs for each enabled device at `Start`, and for each
device passed to `AddDevice` or `UpdateDevice`, which a device added or updated
by the web UI reaches. For each assigned module it calls `Loader.EnsureModule`,
which parses only a module the catalog does not hold.

- It runs outside the poller lock, so a parse does not delay other devices.
- A module that does not load is logged, counted and skipped. The device polls
  the modules that did load.
- It ends by refreshing the exporter's index, so the device's first poll uses
  the new names.

## Whether an object is polled

Two tests apply.

**Per object.** `OIDMetadata.IsPollable` is true when the object has an OID, is
`read-only` or `read-write`, has status `current`, and is not a table or a table
entry. Storage queries use it.

**Per device.** A device with assigned modules uses `selector.Plan`:

- scalars are fetched with GET and must be readable and current;
- tables are fetched by walking the table node, which is `not-accessible` by
  definition, so readability is not tested for it;
- columns and entries of a walked table are not fetched again;
- the module's include and exclude filters and its `max_oids` cap then apply.

Every rejection carries a reason. The web UI shows the plan the poller uses.

A device with no assigned modules uses its profile, or `default` when it names
none.

## Metric names and labels

The exporter resolves a sample's metric name and index labels from an index
built by sweeping the MIB store.

- **Immutable and swapped atomically.** A rebuild creates a complete new index
  and publishes it with one pointer store. A poll never waits for a rebuild.
- **Rebuilt only on change.** `Loader.Revision()` increases after every change
  to the store. Hydration rebuilds the index only when the revision has moved
  since the last successful rebuild, once per device rather than once per
  module.
- **Safe on failure.** A failed rebuild leaves the previous index published and
  is retried at the next hydration.
- **Learned tables are merged in.** The OID learner finds tables no loaded MIB
  describes. They are merged into every published index, and a MIB definition
  wins over a learned table with the same entry OID.
- **A sample with no definition is kept.** It falls back to a raw-OID metric
  name.

A web UI import does not refresh the poller's index: it writes to another store
in another process.

Naming rules are in [../metrics/engineering.md](../metrics/engineering.md), the catalog in
[../metrics/architecture.md](../metrics/architecture.md), and friendly-name
labels in [../metrics/engineering.md](../metrics/engineering.md).

## Trust boundaries

- An uploaded MIB is untrusted input. The upload is limited to 10 MB. Its name
  is reduced to a base name and resolved inside the upload directory, so it
  cannot escape through a path or a symbolic link.
- The web UI API that accepts uploads has no authentication. See
  [security posture](../deployment/architecture.md#6-security-posture).
- `mib-importer` downloads from the URL in `--base-url`. The default is HTTPS,
  but the tool does not require it. It does not verify a checksum or a
  signature.

## Rejected alternatives

- **One catalog shared by both services.** Pebble allows one writer per
  directory.
- **Refusing a module with unresolved IMPORTS.** Its objects that did resolve
  can still be polled, so it loads and is reported as degraded.
- **Failing a device when one module does not load.** One malformed MIB would
  stop all polling of that device.
- **Dropping a sample that no MIB describes.** That loses data silently.

## What it does not do

- It does not keep `DEFVAL` values, BITS positions and names, or textual
  convention definitions. The convention's name and display hint are kept.
- It does not store an import graph, only the names of the imported modules.
- It does not watch MIB files. After an edit:
  - a restart of the web UI or the poller parses the file of a stored module
    again if it has changed since that service parsed it, in `mib.auto_load` or
    not;
  - a re-import with `replace=true` updates the web UI at once. The poller keeps
    its copy until it restarts.
