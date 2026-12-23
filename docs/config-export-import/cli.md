# Configuration export and import — CLI

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

Global flags, including `--server`, `--json` and `--timeout`, are in the
[CLI reference](../cli/cli.md).

## `netmon config export`

| Flag | Type | Default | Effect |
|---|---|---|---|
| `-o`, `--output FILE` | string | stdout | Write to a file, mode 0600 |
| `--document` | bool | off | Print `config.json` alone instead of an archive |
| `--referenced-mibs` | bool | off | Carry only the modules a device or profile assigns |

The command refuses to write an archive to a terminal. With `--output`, `--json`
prints a confirmation object. Without it the output is the payload.

```bash
netmon config export --output netmon-config.tar.gz
netmon config export --document | jq '.devices[] | {name, address}'
```

## `netmon config import <file|->`

| Flag | Type | Default | Effect |
|---|---|---|---|
| `--yes` | bool | off | Apply the import. Without it the command prints the plan and changes nothing. |

`-` reads the archive or document from stdin. `--json` prints the whole report.

```bash
netmon config import netmon-config.tar.gz
netmon config import netmon-config.tar.gz --yes
```

An apply erases the SNMPv3 credentials of the devices it writes. See the
[user guide](user.md#after-an-import-re-enter-snmpv3-credentials).
