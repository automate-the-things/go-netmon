# MIBs — User guide

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

A MIB module tells go-netmon which values a device offers and what they mean.
Import the modules your devices support, then assign them.

## Before you start

- The web UI service is running, and `netmon` can reach it. See
  [../cli/cli.md](../cli/cli.md).
- You have the MIB files, and the files they import.
- Each file is named after the module it declares, for example `ACME-MIB.my`.
  After a restart, a file with another name may not be found when its module has
  to be read again.

## Import your first module

```bash
netmon mib import ACME-MIB.my --tags acme
netmon mib show ACME-MIB --pollable-only
```

In the web UI, open **MIBs** and click **Import MIBs**. An upload can be up to
10 MB.

## Check files before importing

```bash
netmon mib validate ./acme-mibs ./mibs/standard
```

This reads the files locally and contacts no server. Imports are resolved only
from the directories you name, and subdirectories are not searched.

| Result | Meaning |
|---|---|
| `ok` | The module is complete |
| `WARN` | It loads, but some imports are missing |
| `EMPTY` | It loads, but gives no usable objects |
| `FAILED` | It cannot be read |
| `skip` | The file was not checked as a module |

The command fails on `EMPTY` and `FAILED`, not on `WARN`.

## Import modules that depend on each other

Import the modules that define types and identifiers first, such as
`ACME-SMI` and `ACME-TC-MIB`, then the modules that use them. If you imported
them in the wrong order, import the dependent modules again with `--update`.

## Update a module

```bash
netmon mib import --update ACME-MIB.my
```

The module's ID, tags, assignments and filters are kept. Objects the file no
longer defines are removed.

## Assign a module to a device

```bash
netmon device mib add core-router-01 ACME-MIB
```

You can also assign it on the device page of the web UI, or to a profile that
several devices share. The poller loads the module when it receives the
assignment.

## Download Cisco MIBs

Save the device's MIB support list from Cisco as HTML, then:

```bash
mib-importer download --device asr1001 --support-list ./asr1001-supportlist.html
netmon mib import mibs/asr1001/*.my --tags cisco
```

The options are in [cli.md](cli.md).

## Load modules at startup

List them in the poller's configuration, with the directories that hold them:

```yaml
mib:
  paths:
    - "./mibs/standard"
  storage_path: "./data/mib-storage"
  auto_load:
    - "SNMPv2-MIB"
    - "IF-MIB"
```

This list is not a limit. Other modules load when a device needs them. A restart
reads a listed module again only if its file has changed.

## Troubleshooting

| Symptom | What to do |
|---|---|
| "is already imported" | Import it again with `--update`. Deleting it first drops its assignments |
| Import works, but there are no objects | An imported module is missing. Run `netmon mib validate`, import what is missing, then import again with `--update` |
| Values show as bare numbers, without labels or units | A module that defines types is missing. The fix is the same |
| A device polls less than you assigned | Check `gonetmon_mib_module_load_failures_total` on the poller's metrics endpoint. It names the device and the module. Make sure the file is in one of the poller's MIB directories |
| One object is not polled | The device's MIB page in the web UI gives the reason. An object must be readable and current, and pass the assignment's filters |
| Metrics have names like `snmp__1_3_6_1_...` | No loaded module describes those values. Import and assign the module that does |
| Many MIBs are missing after a Cisco download | Read `missing-mibs.txt` in the output directory. Some MIBs are not public |
| Downloads fail with network errors | Check that the base URL is reachable, and lower `--concurrency` |
