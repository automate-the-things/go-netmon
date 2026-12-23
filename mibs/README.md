# MIB files

> **Status: REFERENCE** · Last verified: 2026-12-23
> The MIB files in this repository, what they are for, and their license terms.

| Directory | Contents | Shipped |
|---|---|---|
| `standard/` | IETF and IANA modules, and UPS-MIB: SMI base modules, SNMPv2-MIB, IF-MIB, IP-MIB, TCP-MIB, UDP-MIB, HOST-RESOURCES-MIB and others | yes |
| `asr1001/` | Cisco IOS-XE modules | no |
| `cisco/` | [four Cisco modules](cisco/README.md) for CPU and memory | no |
| `r640/` | Dell, Broadcom and QLogic server modules | no |
| `vendor/` | ATEN and Raritan modules | no |

Only `standard/` is in the container images and in what `scripts/deploy.sh`
installs. Import the other modules you need.

## Using a MIB

- Import a module and assign it to a device:
  [docs/mibs/user.md](../docs/mibs/user.md)
- Commands: [docs/mibs/cli.md](../docs/mibs/cli.md)
- How files are found and parsed:
  [docs/mibs/engineering.md](../docs/mibs/engineering.md)

## Adding a file to this repository

1. Check that its terms permit redistribution.
2. Name the file after the module it declares, with the extension `.txt`, `.my`
   or `.mib`, and put it in the matching directory.
3. Add every module it imports that is not here yet.
4. Run `make validate-mibs`. It checks two sets, and each must resolve without
   the other: `asr1001/`, `standard/`, `cisco/` and `vendor/`, then `r640/` and
   `standard/`.

## License

The MIB files in this directory are not covered by the project's Apache-2.0
license. Each file stays under the copyright and terms stated in its own
header:

- `standard/`: IETF and IANA MIBs, published under the IETF Trust's terms for
  MIB modules, which permit redistribution.
- `asr1001/`, `cisco/`: Cisco Systems MIBs, copyright Cisco Systems, Inc.
- `r640/`: Dell, Broadcom and QLogic MIBs, copyright their respective vendors.
- `vendor/`: ATEN and Raritan MIBs, copyright their respective vendors.

The vendor MIBs are included because the parser tests and `make validate-mibs`
need them, and because each vendor publishes them for use with its devices.
If you are a rights holder and want a file removed, open an issue.
