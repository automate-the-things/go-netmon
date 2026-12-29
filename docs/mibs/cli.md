# MIBs — CLI

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

| Tool | Purpose | Documented |
|---|---|---|
| `mib-importer` | Download Cisco MIBs named in a support list; generate dashboards | here |
| `check-oid` | Print one stored object | here |
| `netmon mib` | List, import, refresh, tag, delete and validate modules | [../cli/cli.md](../cli/cli.md) |

`mib-importer` downloads files. It does not import them into a catalog; see
[user.md](user.md).

A support list is the device's MIB support list page on Cisco's site, saved as
HTML. In the examples, replace `<model>` with your device's model name.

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
their names, in alphabetical order.

```bash
mib-importer parse './<model>-supportlist.html'
```

```
Parsing support list: ./<model>-supportlist.html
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
  --device '<model>' \
  --support-list './<model>-supportlist.html' \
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

Missing MIBs saved to: mibs/<model>/missing-mibs.txt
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

A lower-case extension (`.my`, `.mib`, `.txt`) at the end of the text is removed,
then anything from the first space or parenthesis. The name is converted to upper
case, so a module with a mixed-case name must be downloaded by hand. Duplicates
are dropped and the names are sorted.

Names such as `SNMPv2-SMI`, `SNMPv2-TC` and `SNMPv2-CONF` contain none of these
patterns and are skipped. The repository ships them in `mibs/standard`.

## make import

```bash
make import DEVICE='<model>'
```

Before you run it:

- Save the support list as `mibs/cisco/support-list/<model>-supportlist.html`.
  The repository does not contain it.
- Build `bin/mib-importer` with `make build-mib-importer`.
- Start the Docker stack, so that the `go-netmon` container exists.

The command downloads the MIBs in that file to `mibs/<model>`, copies that
directory into the container as `/app/mibs/<model>`, and restarts the container.
It does not change the configuration, so add `/app/mibs/<model>` to `mib.paths`.
The copy is not on a volume: it is lost when the container is recreated.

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
