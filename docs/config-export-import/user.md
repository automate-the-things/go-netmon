# Configuration export and import — user guide

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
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

2. Read the deletions, which come first, then apply:

   ```bash
   netmon --server http://new.example.com:8082 config import netmon-config.tar.gz --yes
   ```

3. Run step 1 again. The plan must be empty, apart from MIB modules it would
   refresh.

You do not need to import the MIB files first, and you do not need to restart
anything.

## After an import: SNMPv3 credentials of new devices

The file does not hold SNMPv3 user names, protocols or passwords. An import keeps
the ones stored on this instance for a device of the same name. An SNMPv3 device
that is new to this instance arrives without them, and the plan does not warn you.
Edit each new SNMPv3 device and enter its credentials. Until you do, its polls
fail.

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
