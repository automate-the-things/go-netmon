# Configuration export and import — CLI

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

Global flags, including `--server`, `--json` and `--timeout`, are in the
[CLI reference](../cli/cli.md).

## `netmon config export`

It takes no arguments. No flag is required.

| Flag | Type | Default | Effect |
|---|---|---|---|
| `-o`, `--output FILE` | string | stdout | Write to a file, mode 0600 |
| `--document` | bool | `false` | Write `config.json` alone instead of an archive |
| `--referenced-mibs` | bool | `false` | Carry only the modules a device or profile assigns |

With `--output` the file has mode 0600, also when it existed with another mode.
You must be able to read and write the directory of FILE:

- If FILE exists, the command writes a temporary file in the same directory and
  puts it in the place of FILE. A failed write keeps the old file.
- If FILE does not exist, the command creates it. A failed write removes it.

A symbolic link stays, and the file it names is replaced or created. A FILE that
is an open descriptor, such as `/dev/stdout`, or that is not a regular file, such
as a named pipe, is written to directly and keeps its mode. A FILE that ends in a
slash names a directory, so the command refuses it.

The command also refuses these targets and leaves the files that are there:

- `/proc/self/exe` and `/proc/<pid>/exe`, always
- a link in `/proc`, such as one in `/proc/<pid>/map_files`, whose text gives a
  path that holds another file than the one the link opens, or that names a
  deleted file
- a path through such a link to a directory, for example `/proc/<pid>/cwd/FILE`
  after the directory was deleted, or `/proc/<pid>/root/FILE` when that process
  has another root directory
- a symbolic link that the system does not let you follow, for example one of
  another user in a shared directory such as `/tmp`
- a path that leads to another file while the command runs, because a link to
  the file or to one of its directories changed
- a file that another program replaces or creates while the command runs
- a path with more than 40 symbolic links, counting links to directories
- an existing file on a file system that cannot exchange two files in one step,
  such as NFS, unless you own the directory and no other user can write to it

The command refuses to write an archive to a terminal. Without `--output` the
output is the payload, and `--json` has no effect. With `--output` the command
prints a confirmation: `Wrote <file> (<n> bytes)`, or an object with `action`,
`kind` and `ref` under `--json`.

The command does not report a MIB source that the server could not read. The web UI
log names it.

```bash
netmon config export --output netmon-config.tar.gz
netmon config export --document | jq '.devices[] | {name, address}'
```

## `netmon config import <file|->`

The file is required. `-` reads the archive or document from stdin.

| Flag | Type | Default | Effect |
|---|---|---|---|
| `--yes` | bool | `false` | Apply the import. Without it the command prints the plan and changes nothing. |

`--json` prints the whole report. The [API page](api.md) describes it.

```bash
netmon config import netmon-config.tar.gz
netmon config import netmon-config.tar.gz --yes --timeout 10m
```

`--timeout` limits the whole request, 1 minute by default. An import that carries
many MIB sources can need more. The server allows 10 minutes.

The file holds no SNMPv3 credentials. An apply keeps the stored ones of a device
that stays on SNMPv3; a new device arrives without them. See the
[user guide](user.md#after-an-import-snmpv3-credentials-of-new-devices).

## Exit status

| Code | Meaning |
|---|---|
| `0` | Success. A dry run exits `0` whether or not it found changes. |
| `1` | Any error. The reason is on stderr. |
