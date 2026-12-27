# MIBs — CLI

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

| Tool | Purpose | Documented |
|---|---|---|
| `mib-importer` | Download Cisco MIBs named in a support list; generate dashboards | here |
| `check-oid` | Print one stored object | here |
| `netmon mib` | List, import, refresh, tag, delete and validate modules | [../cli/cli.md](../cli/cli.md) |

`mib-importer` downloads files. It does not import them into a catalog; see
[user.md](user.md).

## mib-importer

Build it with `make build-mib-importer`, which writes `bin/mib-importer`.

| Command | Purpose |
|---|---|
| `parse <file>` | Print the MIB names in a support list |
| `download` | Download the MIBs a support list names |
| `import` | Prompt for the values, then download |
| `dashboard` | Generate Grafana dashboards from a MIB store |
| `version`, `-version`, `--version` | Print the version, commit and build date |
| `help`, `-h`, `--help` | Print usage |

| Exit code | Meaning |
|---|---|
| 0 | The command completed, even if some MIBs were missing or failed to download |
| 1 | An error, a missing command or an unknown command |
| 2 | An invalid flag |

### parse

Takes one argument, the support list HTML file. Prints the number of MIBs and
their names, in no particular order.

```bash
mib-importer parse ./support-lists/asr1001-supportlist.html
```

```
Parsing support list: ./support-lists/asr1001-supportlist.html
Found 170 MIBs:

  CISCO-MEMORY-POOL-MIB
  IF-MIB
  ...
```

A file with no recognizable MIB name is an error.

### download

| Flag | Type | Default | Meaning |
|---|---|---|---|
| `--device` | string | required | Device name, used for the output directory |
| `--support-list` | string | required | Support list HTML file |
| `--base-url` | string | `https://raw.githubusercontent.com/cisco/cisco-mibs/main/v2` | Where to download from |
| `--output` | string | `./mibs/<device>` | Output directory |
| `--overwrite` | bool | false | Replace files that exist |
| `--concurrency` | int | 10 | Maximum parallel downloads; at least 1 |
| `--no-progress` | bool | false | Do not print progress |

```bash
mib-importer download \
  --device nexus9000 \
  --support-list ./support-lists/nexus9000-supportlist.html \
  --concurrency 20
```

```
=== Download Complete ===
Total MIBs:       203
Downloaded:       185
Already Exists:   0
Not Found:        18
Failed:           0
Success Rate:     91.1%
Duration:         12.3s

Missing MIBs saved to: mibs/nexus9000/missing-mibs.txt
```

The success rate is `(Downloaded + Already Exists) / Total`. Failures other than
"not found" are listed under `Failed downloads:`.

- Each MIB is requested as `<base-url>/<NAME>.my`. After a 404 one alternative
  is tried: the name with `-MIB` added, or removed if it was there. Any other
  error counts the MIB as failed.
- A file is saved as `<NAME>.my`, whichever name was found. It is written to
  `<NAME>.my.tmp` and then renamed.
- `missing-mibs.txt` is written only when a MIB was not found.
- Each request times out after 30 seconds. No flag changes this.

### import

Prompts for the support list, the device name and a confirmation, then downloads
with the default URL, output directory and concurrency. It never overwrites a
file. It prints the same report as `download`.

```bash
mib-importer import
```

### dashboard

`generate <module>`, `generate-all`, `list` and `clean` are described in
[../dashboard-generation/cli.md](../dashboard-generation/cli.md). They open the MIB
store, so they fail while the poller holds it.

```bash
mib-importer dashboard list --pollable
```

### Support list format

Names are read from `<td>` and `<li>` elements. The text must be 3 to 100
characters long and contain, ignoring case, one of `CISCO-`, `-MIB`,
`-CAPABILITY`, `IF-`, `IP-`, `TCP-`, `UDP-` or `RFC`.

The name is converted to upper case. An extension (`.my`, `.mib`, `.txt`) and
anything from the first space or parenthesis are removed. Duplicates are
dropped and the names are sorted.

Names such as `SNMPv2-SMI`, `SNMPv2-TC` and `SNMPv2-CONF` contain none of these
patterns and are skipped. The repository ships them in `mibs/standard`.

## make import

```bash
make import DEVICE=asr1001
```

Downloads the MIBs in `mibs/cisco/support-list/<DEVICE>-supportlist.html` with
`bin/mib-importer`, copies `mibs/<DEVICE>` into the `go-netmon` container as
`/app/mibs/<DEVICE>`, and restarts it. It does not change the configuration, so
add that directory to `mib.paths`.

## check-oid

Prints the name, module, type and polling flags of one stored object.

```bash
go run ./cmd/check-oid 1.3.6.1.2.1.2.2.1.10
```

It takes one argument, the OID, after the flag:

| Flag | Default | Meaning |
|---|---|---|
| `-storage` | `mib.storage_path` of the file `CONFIG_PATH` names, or `./data/mib-storage` when there is no such file | MIB store to open |

A relative path is relative to the working directory, as in the poller. In the
container that is `/app`, so the default store is `/app/data/mib-storage`.

It fails while the poller holds the store. It exits 1 when the argument is
missing, the configuration is invalid and `-storage` is not given, the store
does not exist or cannot be opened, or the OID is not stored. It is a
development tool and is not part of a release.
