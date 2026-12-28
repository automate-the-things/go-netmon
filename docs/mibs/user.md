# MIBs — User guide

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-28
> Conflicts with this document are defects. Fix them here first.

A MIB module tells go-netmon which values a device offers and what they mean.
Import the modules your devices support, then assign them.

## Before you start

- The web UI service is running, and `netmon` can reach it. See
  [../cli/cli.md](../cli/cli.md).
- You have the MIB files, and the files they import.
- Each file is named after the module it declares, for example `ACME-MIB.my`.
  The poller cannot load an assigned module from a file with another name. Use
  the extension `.my`, `.mib` or `.txt`, in lower case, and no other dot in the
  name.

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
| `FAILED` | It cannot be parsed |
| `skip` | It is not a MIB module, or the file cannot be opened |

The command fails on `EMPTY` and `FAILED`, not on `WARN`.

## Import modules that depend on each other

Import the modules that define types and identifiers first, such as
`ACME-SMI` and `ACME-TC-MIB`, then the modules that use them. If you imported
them in the wrong order, import the dependent modules again with `--update`.

## Update a module

```bash
netmon mib import --update ACME-MIB.my
```

The web UI uses the new version at once. The module's ID, tags, assignments and
filters are kept. Objects the file no longer defines are removed.

The poller keeps its earlier copy until you restart it. At startup it reads a
module again if the file it loaded the module from has changed, so upload the
new version under the same file name.

## Assign a module to a device

```bash
netmon device mib add core-router-01 ACME-MIB
```

You can also assign it on the device page of the web UI, or to a profile that
several devices share. The poller loads the module when it receives the
assignment.

## Download Cisco MIBs

Open the device's MIB support list page on Cisco's site and save it as HTML. Then
run these commands, with `<model>` replaced by your device's model name:

```bash
mib-importer download --device '<model>' --support-list './<model>-supportlist.html'
netmon mib import 'mibs/<model>'/*.my --tags cisco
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

This list is not a limit. Other modules load when the poller reads the web UI's
configuration at startup, or when a device that uses them is added. A restart
reads a stored module again only if its file has changed.

## Troubleshooting

| Symptom | What to do |
|---|---|
| "is already imported" | Import it again with `--update`. Deleting it first drops its assignments |
| Import works, but there are no objects | An imported module is missing. Run `netmon mib validate`, import what is missing, then import again with `--update` |
| Values show as bare numbers, without labels or units | A module that defines types is missing. Import it, import the module again with `--update`, then restart the poller |
| A device polls less than you assigned | Check `gonetmon_mib_module_load_failures_total` on the poller's metrics endpoint. It names the device and the module. Make sure the file is in one of the poller's MIB directories and is named after its module. After the first import on a new Docker install, restart the poller |
| One object is not polled | The device's MIB page in the web UI gives the reason. An object must be readable and current, and pass the assignment's filters. `capped-by-max-oids` means the assignment's maximum number of objects was reached first: raise it, or exclude objects you do not need |
| Metrics have names like `snmp__1_3_6_1_...` | No loaded module describes those values. Import and assign the module that does |
| Many MIBs are missing after a Cisco download | Read `missing-mibs.txt` in the output directory. Some MIBs are not public. Names are requested in upper case, so download a module with a mixed-case name by hand |
| Downloads fail with network errors | Check that the base URL is reachable, and lower `--concurrency` |
