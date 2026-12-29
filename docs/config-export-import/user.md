# Configuration export and import — user guide

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

Copy a configuration to another instance, or keep a reviewable copy.

## Export

```bash
netmon --server http://old.example.com:8082 config export --output netmon-config.tar.gz
```

The file holds SNMP community strings in clear text. Protect it like a password.
Add `--referenced-mibs` to leave out MIB files no device or profile uses.

## Import

An import makes the instance match the file. **A device, profile or assignment
that is not in the file is deleted.** MIB modules are never deleted.

1. Look at the plan. This changes nothing:

   ```bash
   netmon --server http://new.example.com:8082 config import netmon-config.tar.gz
   ```

2. Read the deletions, which come first under `Profiles` and under `Devices`. Then
   apply:

   ```bash
   netmon --server http://new.example.com:8082 config import netmon-config.tar.gz --yes --timeout 10m
   ```

   The command waits 1 minute unless you pass `--timeout`. A file with many MIB
   modules can take longer.

3. Run step 1 again. The plan must be empty, apart from MIB modules marked
   `refresh` or `present`.

You do not need to import the MIB files first. If the web UI log reports that a push
to the poller failed, apply the same file again. If the device was deleted, restart
the poller instead.

The web UI can export and import the same files.

## After an import: SNMPv3 credentials of new devices

The file does not hold SNMPv3 user names, protocols or passwords. An import keeps
the ones stored on this instance for a device of the same name. An SNMPv3 device
that is new to this instance arrives without them, and the plan does not warn you.
Edit each new SNMPv3 device and enter its credentials. Until you do, the poller
refuses the device and does not poll it.

A device that the file changes from SNMPv3 to SNMPv1 or v2c loses its stored
SNMPv3 credentials.

## Undo an import

An apply saves the previous configuration first and prints where. The file is on
the web UI host, in `config-backups` beside the web UI database. Import that file
to go back. It does not hold SNMPv3 credentials: enter them again for an SNMPv3
device that the import deleted or changed to SNMPv1 or v2c.

## When an import is refused

| Message | What to do |
|---|---|
| Missing MIB modules | Import the named modules, or use an archive that carries them. |
| Unsupported schema version | Use a file written by a compatible go-netmon version. |
| Validation problems | Fix every listed field in `config.json`. |
| A MIB source does not parse | The configuration is unchanged. Fix or remove the named module. |
| Safety export failed | Make `config-backups` writable by the web UI. |
| SNMP version refused | This is a FIPS build. Configure the device for SNMPv3. |
| The request timed out | Pass a longer `--timeout`. Then look at the plan again: the import may have been applied in part or in full. |
