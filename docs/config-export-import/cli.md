# Configuration export and import — CLI

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

Global flags, including `--server`, `--json` and `--timeout`, are in the
[CLI reference](../cli/cli.md).

## `netmon config export`

| Flag | Default | Effect |
|---|---|---|
| `-o`, `--output FILE` | stdout | Write to a file, mode 0600 |
| `--document` | off | Print `config.json` alone instead of an archive |
| `--referenced-mibs` | off | Carry only the modules a device or profile assigns |

The command refuses to write an archive to a terminal. With `--output`, `--json`
prints a confirmation object. Without it the output is the payload.

```bash
netmon config export --output netmon-config.tar.gz
netmon config export --document | jq '.devices[] | {name, address}'
```

## `netmon config import <file|->`

| Flag | Default | Effect |
|---|---|---|
| `--yes` | off | Apply the import. Without it the command prints the plan and changes nothing. |

`-` reads the archive or document from stdin. `--json` prints the whole report.

```bash
netmon config import netmon-config.tar.gz
netmon config import netmon-config.tar.gz --yes
```

The file holds no SNMPv3 credentials. An apply keeps the stored ones of a device
that stays on SNMPv3; a new device arrives without them. See the
[user guide](user.md#after-an-import-snmpv3-credentials-of-new-devices).
