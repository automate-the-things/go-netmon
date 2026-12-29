# MIBs — Engineering

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

The contracts of the MIB packages: what the parser returns, how objects are
stored and loaded, and how a device's objects are selected. The design is in
[architecture.md](architecture.md). Parsing uses **gosmi**, a Go port of libsmi;
storage uses **PebbleDB**.

## 1. Parser (`internal/mib/parser/parser.go`)

The parser wraps gosmi. gosmi keeps global state and is not safe for concurrent
use, so every parser entry point takes one package-wide lock (`gosmiLibrary`).

```go
type Parser struct {
    paths []string // MIB search paths
}
```

Main methods:

- `Init()`: initializes gosmi and registers the search paths.
- `Reload()`: shuts gosmi down and initializes it again, picking up files added
  to the search paths.
- `LoadModule(name)`: loads a module and returns its `ModuleInfo`.
- `ParseModule(name)`: returns an `OIDMetadata` for every node that has an OID.
  `ParseModuleWithReport(name)` does the same and also returns a `ParseReport`
  whose `Unresolved` lists the objects that came out without an OID,
  `MissingImports` the modules named in IMPORTS that could not be loaded, and
  `Untyped` the scalars and columns kept without a resolved type. See §1.6.
  If no object resolved, it reloads gosmi once and parses the module's file
  again, because gosmi caches a failed import. The modules it imports are read
  again from the files they came from.
- `GetTableInfo(name)`: returns a `TableInfo` for every table node in the module.
- `LoadModuleFromFile(path)`: loads the module in one file, adding the file's
  directory to the search path for that load only. The file name may differ from
  the module name; the returned `ModuleInfo.Name` is the declared name. A module
  gosmi already holds is returned as it was first read.
- `LoadUploadedFile(path, files)`: loads the module in exactly this file, for an
  import. It reloads gosmi first if a module of the declared name is already
  loaded. The modules it imports, directly or through others, are then read again
  from the files they were loaded from, before the module itself. The function
  `files` gives the file of a module that gosmi neither holds nor finds by name.
- `LoadExactFile(path, files)`: reloads gosmi, then loads the module in exactly
  this file, with the modules it imports as above. The undo of a failed import
  uses it.
- `MissingDependencies(names...)`: lists those of the modules, and of all they
  import, that are not loaded.
- `Close()`: shuts gosmi down and drops every module it has loaded.

### 1.1 What `parseNode` extracts

For each node: numeric OID (rendered with `node.RenderNumeric()`; for a table
entry gosmi cannot render, the OID is derived from its first child), name,
module, description, type, units, enum values, range bounds, display hint,
access, status, parent, and for table rows the index and `AUGMENTS` information.
It then sets the node flags (`IsScalar`, `IsTable`, `IsTableEntry`, `IsColumn`),
`ObjectClass`, `IsChartable`/`ChartType`, `IsDisplayable` and `Pollable`.

A `NodeNode` is marked scalar only when it has a type; organizational nodes such
as `system` carry none.

Type, units, enums, ranges and display hint are all read from the **resolved**
gosmi type (`node.SmiType`), never from `node.SmiType.GetRaw()`. `GetRaw` returns
the type exactly as written in the SYNTAX clause, which for a subtyped textual
convention such as `DisplayString (SIZE (0..255))` is an anonymous type with no
name, no `DISPLAY-HINT` and no `UNITS`.

### 1.2 Type, access and status strings

`Type` and `Syntax` hold the declared type name (`Counter32`, `DisplayString`,
`TruthValue`). Only when the resolved type has no name does the parser fall back
to the base type:

| gosmi base type | String |
|-----------------|--------|
| `BaseTypeInteger32` | `Integer32` |
| `BaseTypeInteger64` | `Integer64` |
| `BaseTypeUnsigned32` | `Unsigned32` |
| `BaseTypeUnsigned64` | `Unsigned64` |
| `BaseTypeOctetString` | `OctetString` |
| `BaseTypeObjectIdentifier` | `ObjectIdentifier` |
| `BaseTypeEnum` | `Integer` |
| `BaseTypeBits` | `Bits` |
| anything else | `Unknown` |

Access: `not-accessible`, `read-only`, `read-write`, `accessible-for-notify`,
otherwise `unknown`.
Status: `current`, `deprecated`, `obsolete`, `mandatory`, `optional`, otherwise
`unknown`.

### 1.3 Tables

`GetTableInfo` finds the table nodes of a module and, for each, records the table
OID and name, the description, the entry (row) OID, the index column names and
resolved index columns, whether the `INDEX` clause ends with `IMPLIED`, and the
column OIDs in column order.

### 1.4 Information captured

Besides OID, name, description, type, access, status and table structure, the
parser captures:

1. **Enumeration values**: `OIDMetadata.EnumValues` maps each value to its label
   (`ifOperStatus` gives `{1: up, 2: down, 3: testing, ...}`).
2. **Range constraints**: `RangeMin`/`RangeMax`, collapsed to the outer bounds
   when a type declares several disjoint ranges.
3. **UNITS**, from the type (overlaid with the OBJECT-TYPE's own clause).
4. **DISPLAY-HINT**, resolved through the textual convention.
5. **Textual convention names**: `DisplayString`, not `OctetString`.
6. **Index types**: `IndexColumns []IndexColumn` records each index column's
   name, OID, type, base type, `IMPLIED` flag and fixed length, so composite and
   string-valued indexes decode from their declared types.

`internal/mib.FormatValue` uses this metadata to render values as text. The CLI
and the metrics exporter share it. See [../cli/cli.md](../cli/cli.md).

### 1.5 Information not captured

1. **BITS positions and names**: only the type name `Bits` is kept.
2. **Default values**: `DEFVAL` is not stored.
3. **Import dependencies**: `ModuleInfo.Imports` holds names only; the graph is
   not resolved or validated (gosmi loads IMPORTS through its search path).
4. **Textual convention definitions**: a TC's name and display hint are kept, but
   the definition is not stored separately.
5. **Augmentation**: `Augments` holds the name of the augmented row; the
   relationship is not otherwise modeled.

### 1.6 Unresolved IMPORTS

A module with a missing import still loads. What it loses depends on what was
imported:

- **The parent identifier is missing.** The object has no OID. It is discarded
  and listed in `ParseReport.Unresolved`.
- **Only a type is missing.** The object keeps its OID and is listed in
  `ParseReport.Untyped`. Its `Type`, `Units`, `DisplayHint` and `EnumValues` are
  empty, so an enumeration polls as a bare integer.

`ParseReport.Err()` returns an `*UnresolvedImportsError` with `Module`, `Missing`
and `Untyped`, matched by `errors.Is(err, ErrUnresolvedImports)`. It is a
warning: the parse error is nil. `Err()` is nil when no import is missing and no
object is untyped, even if `Unresolved` is not empty, so check
`UnresolvedCount()` as well.

| Consumer | What it does with the result |
|---|---|
| Loader | Logs a warning; `LoadModule` returns nil |
| Web UI import | Returns success with `unresolved`, `unresolved_imports` and `untyped` |
| `netmon mib validate` | Prints a `WARN` line and does not fail |
| Metric catalog | Counts untyped objects as `kind="unknown"` in `gonetmon_catalog_unknown_kind` |

## 2. Data model (`internal/mib/types.go`)

`OIDMetadata` is the stored record for one object:

- Identity: `OID`, `Name`, `Module`, `Parent`.
- Type: `Type`, `Syntax`, `Units`, `Access`, `Status`, `Description`.
- Structure flags: `IsScalar`, `IsTable`, `IsTableEntry`, `IsColumn`, plus
  `Index`, `IndexColumns`, `Augments`, `TableOID`, `EntryOID`, `IsIndex`,
  `IndexFor`.
- Classification: `ObjectClass` (`scalar`, `table_node`, `entry_node`,
  `index_column`, `status_column`, `metric_column`, `unknown`) and `Pollable`.
- Display: `DisplayHint`, `EnumValues`, `RangeMin`, `RangeMax`, `IsChartable`,
  `IsDisplayable`, `ChartType`.
- Bookkeeping: `CreatedAt`, `UpdatedAt`, `Tags`.

`ModuleInfo`: `Name`, `Path`, `Organization`, `ContactInfo`, `Description`,
`Revision`, `Imports`, `OIDCount`, `LoadedAt`, `Tags`. `Revision` is never set.

`TableInfo`: `OID`, `Name`, `Module`, `Description`, `Indexes`, `Columns` (column
OIDs), `EntryOID`, `IndexColumns`, `Implied`.

### 2.1 Pollability and type classification

`IsPollable()` is true when **all** of these hold:

1. the object has an OID;
2. access is `read-only` or `read-write`;
3. status is `current`;
4. it is not a table or a table entry (the columns are pollable).

`IsCounter()`: `Counter32`, `Counter64`, `Counter`, `TimeTicks` (counter-like,
monotonically increasing). `IsGauge()`: `Gauge32`, `Gauge`, `Integer32`,
`Integer`, `Unsigned32`. `IsString()`: `OctetString`, `DisplayString`. The parser
and the dashboard generator use all three. The metric catalog uses only
`IsCounter()`.

`IsPollable()` is the per-object test used by storage queries. What a device
actually polls is decided by the selection rules in section 5.

## 3. Storage (`internal/mib/storage/storage.go`)

`Storage` wraps a PebbleDB directory opened with a 64 MB cache and
`MaxOpenFiles` 500. A `sync.RWMutex` gives writers the exclusive lock and readers
the shared lock. The typed errors are `*ModuleRequiredError`, `*WriteError` and
`*IndexError`. A record that does not exist and a record that cannot be read both come
back as untyped errors, so a caller can only tell them apart by the text.

### 3.1 Key schema

| Prefix | Key | Value |
|--------|-----|-------|
| `oid:` | `oid:1.3.6.1.2.1.1.1` | JSON `OIDMetadata` |
| `mod:` | `mod:SNMPv2-MIB` | JSON `ModuleInfo` |
| `tbl:` | `tbl:IF-MIB:ifTable` | JSON `TableInfo` |
| `name:` | `name:SNMPv2-MIB:sysDescr` | the OID key it points at |
| `midx:` | `midx:SNMPv2-MIB:1.3.6.1.2.1.1.1` | the OID key it points at |
| `midxdone:` | `midxdone:SNMPv2-MIB` | presence only |

The module index prefixes deliberately do not begin with `mod`. A prefix such as
`modoid:` would sort inside the `["mod:", "mod;")` range that `ListModules` and
`Count` scan, so index entries would be walked as if they were module records.

### 3.2 Operations

- `StoreOID(meta)`: writes three entries in one atomic batch: the record, the
  name entry and the module index entry. The record is keyed by OID, or by
  `module:name` for an object with no numeric OID (the same convention is used
  in the name and module index keys). `DeleteOID` removes all three, so an index
  entry never outlives its record.
- `GetOID(oid)`: direct key lookup.
- `GetOIDByName(module, name)`: two steps, name entry to OID key to record.
- `ListOIDs(prefix)`: range scan over `[key, key+"/")` (see `oidScanBounds`). The
  prefix matches whole sub-identifiers, so `1.3.6.1.2.1.2` selects that subtree
  without also matching `1.3.6.1.2.1.20`.
- `ListModuleOIDs(module)`: reads one module's objects through the `midx:` index.
  Cost is proportional to the module, not the store. An unknown module returns an
  empty result; an empty module name returns `*ModuleRequiredError`.
- `GetPollableOIDs(module)`: `ListModuleOIDs` for a named module, every module
  for `""`, keeping only objects where `IsPollable()` is true.
- `StoreTable` / `StoreModule` and their getters: table records are keyed
  `tbl:<module>:<name>`.
- Also present: `DeleteObject`, `DeleteModule`, `ListModules`, `Count`,
  `GetTable` and `ListTables`.

Do not filter `ListOIDs("")` by module: it deserializes the whole store. Use
`ListModuleOIDs`.

### 3.3 Index migration

A store written before the module index existed holds OID records with no
`midx:` entries. The first module lookup against such a store falls back to a
full scan and backfills the index from it. Because the scan has already
deserialized every record, it indexes **every** module it sees, not only the one
requested, and marks the requested module done even when it has no objects. One
scan therefore repairs the whole store; no re-import is needed after an upgrade.

### 3.4 Lookup cost

| Operation | Cost |
|-----------|------|
| `GetOID` | one key lookup |
| `GetOIDByName` | two key lookups |
| `ListOIDs(prefix)` | range scan over the matching objects |
| `ListModuleOIDs(module)` | module index scan over the module's objects |
| `GetPollableOIDs(module)` | module index scan plus the `IsPollable` filter |
| `GetPollableOIDs("")` | full scan plus filter |
| `ListModules()` | range scan over module records |

`BenchmarkModuleLookup` in `internal/mib/storage/storage_bench_test.go` compares
the indexed lookup with a full scan across store sizes; run it for numbers on
your hardware.

## 4. Loading (`internal/mib/loader/loader.go`)

### 4.1 Operations

| Method | Behavior |
|---|---|
| `Load()` | Loads the built-in profiles, then calls `EnsureModuleCurrent` for each `mib.auto_load` name and parses every other stored module whose file is newer than its stored copy. A module that fails is logged and skipped |
| `LoadModule(name)` | Parses and replaces the stored module unconditionally |
| `EnsureModule(name)` | Parses only a module the store does not hold. Takes the declared name only; a file name is an error. Ignores the file's age |
| `EnsureModuleCurrent(name)` | Also parses when the file is newer than the stored `LoadedAt`. Used by `Load`, and by the web UI at startup |
| `HasModule(name)` | Reports whether the store holds the module that declares the name |
| `Revision()` | A counter that increases after each load that wrote to the store |
| `SetProgress(p)` | Installs a function that `Load` calls after each module. Call it before `Load` |
| `GetStorage()`, `GetParser()` | Return the concrete `*storage.Storage` and `*parser.Parser` |
| `GetProfileManager()` | Returns the `*profiles.Manager` with the built-in profiles |
| `ListLoadedModules()` | Returns the names of the stored modules |
| `Close()` | Closes the parser and the store |

The web UI depends on the `MIBLoader` interface in `internal/webui/api/server.go`:
`LoadModule`, `EnsureModuleCurrent`, `GetParser` and `GetStorage`. `GetStorage().ListModules()`
lists the stored modules with their metadata.

`LoadModule` parses the module and its tables first, then clears the old module
and stores each object, each table and last the `ModuleInfo`, then increases the
revision. A parse failure leaves the stored copy unchanged. A failure to store
one object is logged and the rest are stored, but the module record is not
written and the error is returned, so the next `EnsureModule` loads the module
again. A failure to store a table is logged and skipped; a failure to store the
module record is returned. Clearing a module does not delete its `tbl:` records,
so a table the file no longer defines stays in the store.

`LoadModule` does not call `Reload`. gosmi keeps each module it has loaded, so a
second load of an edited file in the same process stores the earlier content.
`Load` therefore lists the changed modules before it parses anything, and an
edited file takes effect at the next start. A stored module whose file cannot be
read keeps its objects, and `Load` logs one warning for it.

A web UI import does not wait for a restart: it loads the uploaded file with
`LoadUploadedFile` first, and is refused if the parser holds the module from
another file. `LoadModule` then stores the module the parser holds, also when
another file declares it or has its name.

A web UI import finds a module that is stored under another file name by its MIB
record, or else by the path in the loader's store, so a refresh also works after a
restart. A refresh is refused, before anything is stored, when an object would
lose its OID or its type because a module the stored version already imported
cannot be loaded, itself or through one it imports. An import that is new in the
uploaded version does not refuse it.

### 4.2 File names and module names

gosmi finds a module by file name: the text before the first dot is the name, and
the rest must be `my`, `mib`, `mi2` or `txt` in lower case, or absent. It ignores
a search directory that does not exist when the parser starts, until gosmi is
initialized again.

A module is stored under the name it declares. Assigned and enabled modules are
looked up by that name only (`EnsureModule`). `LoadModule` and
`EnsureModuleCurrent` also accept the name of the module's file, so a name in
`mib.auto_load` may be one. The declared name wins: a file name counts only when
no file declares a module of that name. A module is not parsed again on the next
start unless its file has changed. A file whose path is unknown or that cannot
be read counts as unchanged.

When gosmi finds no file with the name of a module, or the file of that name
declares another module, `moduleFiles` (`modulefile.go`) looks for the file that
declares it. It reads each file in the search directories, of any extension, up
to the word `DEFINITIONS`, and keeps the result for the process; a later lookup
reads only files that are new or have another time or size. If several files
declare the module, it takes the one the stored copy came from, else the first
by search directory and then by file name, and logs all of them. A file named
after the module that declares it, or whose header cannot be read, is never
replaced by another one, even if it does not parse.

A changed module is parsed again only from the file its stored copy came from,
even if another file is named after the module. The loader compares the path and
the declared name of what gosmi read with the stored record before it replaces
anything. If gosmi read another copy first, the loader calls `Reload` and asks
for the stored file. If gosmi cannot open that file, the stored objects stay and
`Load` logs a warning. If the file now declares another module, the module is
looked up again by its declared name.

Three limits apply to a file whose name differs from its module:

- gosmi resolves `IMPORTS` by file name only, so a module that imports from such
  a file does not find it. Only a web UI import does (§4.1).
- A file with the same name in an earlier search directory hides it.
- A device must be assigned the declared name: the file name is reported as a
  module that cannot be loaded.

Name a file after the module it declares to avoid all three.

### 4.3 Concurrency

- gosmi keeps global state, so every parser entry point takes one package-wide
  lock.
- The loader holds one mutex across the parse and the store write.
- `EnsureModule` checks the store before and after taking that mutex, so
  concurrent callers parse a missing module once.

### 4.4 Errors

`StoreOpenError`, `StoreError`, `ParserInitError`, `ProfileLoadError`,
`ModuleLoadError` (`Module`, `Op`, `Err`), `ModuleNotFoundError` and
`CloseError`, in `internal/mib/loader/errors.go`.

## 5. Selection

### 5.1 Devices with explicit modules

When a device has `modules` assigned, `Poller.newWorker`
(`internal/poller/poller.go`) reads only those modules with
`ListModuleOIDs` and passes the objects to `selectModuleOIDs`
(`internal/poller/selection.go`), which calls `selector.Polled(objects, modules,
moduleFilters)` in `internal/mib/selector/plan.go`.

`selector.Plan` returns a `Decision` (`Object`, `Kind`, `Polled`, `Reason`) for
every object, and `Polled` is `Plan` with the rejected objects dropped. The
poller and the web UI therefore use one rule. Highlights:

- Scalars are fetched with GET and must be readable.
- Tables are fetched by walking the table node. The table node is itself
  `not-accessible` in practice, so readability is not the test for it.
- Columns and entry nodes are redundant once their table is walked
  (`covered-by-table-walk`).
- Per-module filters (include and exclude patterns, `max_oids`) narrow further. The
  columns of a table that the patterns reject are judged one by one.
- `max_oids` is spent in the order of the objects, and a walked table counts as
  one. A table the cap drops is not walked: its entry node and the readable
  columns after it that pass the patterns are `capped-by-max-oids` too.
- Objects without an OID are rejected as `unresolved-oid`.

The reasons are `polled`, `module-disabled`, `not-accessible`, `not-current`,
`covered-by-table-walk`, `excluded-by-filter`, `not-included-by-filter`,
`capped-by-max-oids` and `unresolved-oid`.

### 5.2 Devices with a profile

A device with no modules uses its profile (`default` when unset):
`Manager.SelectOIDsForProfile` in `internal/mib/profiles/manager.go` converts the
profile to a `selector.DeviceProfile` and calls `Selector.SelectOIDs`.

`DeviceProfile` has `Modules`, `IncludeOIDs`/`ExcludeOIDs` (regexes on the OID),
`IncludeNames`/`ExcludeNames` (regexes on the name), `IncludeTables` and
`MaxOIDs`. A pattern that is not a valid regular expression is ignored.
`SelectOIDs`:

1. Collects the pollable OIDs of each listed module (a module that is not
   loaded adds none; one that cannot be read fails the selection). With no
   modules it takes every module.
2. Applies the exclude patterns, then the include patterns.
3. Truncates to `MaxOIDs` when that is greater than zero.

`IncludeTables` has no effect: step 1 returns only pollable objects, which never
include a table or an entry.

### 5.3 Built-in profiles (`internal/mib/profiles/builtin.go`)

| Profile | Modules | Excluded names | MaxOIDs |
|---------|---------|----------------|---------|
| `default` | SNMPv2-MIB, IF-MIB | none | none |
| `cisco-ios` | SNMPv2-MIB, IF-MIB, IP-MIB, CISCO-PROCESS-MIB, CISCO-MEMORY-POOL-MIB | deprecated, obsolete | none |
| `cisco-ios-with-tables` | same as `cisco-ios` | deprecated, obsolete | none |
| `cisco-nexus` | same as `cisco-ios` | deprecated, obsolete | none |
| `juniper-mx` | SNMPv2-MIB, IF-MIB, IP-MIB | deprecated | none |
| `arista-eos` | SNMPv2-MIB, IF-MIB, IP-MIB | deprecated | none |
| `generic-router` | SNMPv2-MIB, IF-MIB, IP-MIB, TCP-MIB, UDP-MIB | deprecated, obsolete | 100 |
| `generic-switch` | SNMPv2-MIB, IF-MIB | deprecated, obsolete | 80 |
| `interfaces-only` | IF-MIB | deprecated | 50 |

An excluded name is one that contains the word. `generic-switch` includes only
names matching `^sys.*` and `^if.*`, and `interfaces-only` only `^if.*`.

## 6. Exporter index (`internal/metrics/mib_index.go`, `table_index_cache.go`)

`mibIndex` holds the metric name of every instantiable object, the index
structure of every table, the column-to-table map, the status columns that
supply friendly-name labels, and the metric catalog.

- Its contents do not change after it is published through an `atomic.Pointer`.
- `TableIndexCache.Refresh` sweeps the store and publishes a new index. Rebuilds
  are serialized by a mutex that readers never take.
- Every OID key, and `TableIndexInfo.EntryOID`, has a leading dot.
- The table lookup is memoized inside the index, so a new index drops the
  answers derived from the old one.
- The name and table lookups allocate nothing.
- Friendly names are learned from SNMP responses, not from MIBs. They live
  outside the index, per device, and are dropped when the device is removed.

`Poller.refreshMetricMetadata` calls `Refresh` only when `Loader.Revision()` has
moved since the last successful rebuild. A module loaded outside hydration is
picked up by the next hydration.

## 7. Configuration

| Key | Default | Meaning |
|---|---|---|
| `mib.paths` | `./mibs/standard` | Directories searched for MIB files |
| `mib.storage_path` | `./data/mib-storage` | The poller's catalog |
| `mib.auto_load` | none | Modules loaded at startup |

| Setting | Service | Default | Meaning |
|---|---|---|---|
| `MIB_UPLOADED_PATH` | poller, environment | `/app/data/uploaded` | Uploaded-MIB directory, added to `mib.paths` |
| `-mib-storage` | web UI, flag | `data/mibs` | Directory for MIB files; uploads go to `uploaded/` below it |
| `-mib-catalog` | web UI, flag | `data/mib.db` | The web UI's catalog |

## 8. Observability

| Metric | Meaning |
|---|---|
| `gonetmon_mib_module_load_failures_total{device,module}` | An assigned module that did not load. The device polls less than configured |
| `gonetmon_mib_index_objects` | Instantiable MIB objects in the published index |
| `gonetmon_mib_index_tables` | Tables with usable index metadata |
| `gonetmon_mib_index_rebuilds_total{outcome}` | Rebuild attempts, `success` or `error` |
| `gonetmon_mib_index_last_rebuild_timestamp_seconds` | Time of the last successful rebuild |
| `gonetmon_metric_name_unresolved_samples_total{device}` | Samples that fell back to a raw-OID name |

Many unresolved samples with few indexed objects mean a stale index. Many
unresolved samples with a complete index mean no loaded MIB describes those
OIDs.

## 9. Tests

| Command or file | Covers |
|---|---|
| `make test-mib` | The MIB packages |
| `make test-mib-loader`, `make bench-mib-loader` | Loading, and the cost of a parse against a lookup |
| `make validate-mibs` | The MIB trees in `mibs/` |
| `internal/mib/parser/unresolved_imports_test.go` | The typed result for unresolved IMPORTS |
| `internal/mib/loader/freshness_test.go` | When a restart parses again, including differing file names |
| `internal/mib/loader/modulefile_test.go` | Changed files outside `mib.auto_load`, and finding the file that declares a module |
| `internal/mib/loader/revision_test.go` | The revision moves only when the store changes |
| `internal/metrics/mib_index_test.go` | Late-loaded modules, failed rebuilds, concurrent poll and refresh, allocation-free lookups |
| `internal/poller/metric_metadata_test.go` | One rebuild per device, none when nothing loaded, retry after failure |

## 10. Adding a MIB file to the repository

The directories are listed in [mibs/README.md](../../mibs/README.md). Only
`mibs/standard` is in the container images and in what `scripts/deploy.sh`
installs.

1. Check that the file's terms permit redistribution.
2. Name the file after the module it declares, with the extension `.txt`, `.my`
   or `.mib`, and put it in the matching directory.
3. Add every module it imports that is not in the repository yet.
4. Run `make validate-mibs`. It checks two sets, and each must resolve without
   the other: `asr1001`, `standard`, `cisco` and `vendor`, then `r640` and
   `standard`.
