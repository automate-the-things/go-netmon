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

With `--output` a regular FILE has mode 0600 before the first byte is written, also
when it existed with another mode. If the command cannot set the mode, for example
on a file of another user, it fails without changing the file.

An existing file is emptied and written in place. A failed write therefore leaves
an incomplete file, and a program that already had the file open can still read it.
To keep a complete old copy, export to a new name.

Symbolic links are followed as by any other program. A pipe, terminal or device is
written directly and keeps its mode.

Without `--output` the command refuses to write an archive to a terminal, the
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
