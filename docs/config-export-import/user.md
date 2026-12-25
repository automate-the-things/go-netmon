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

You do not need to import the MIB files first. You need to restart the poller only
if the web UI log reports that a push to it failed.

## After an import: re-enter SNMPv3 credentials

The file does not hold SNMPv3 user names or passwords, and an import erases the
ones already stored for every device it writes. The plan does not warn you. After
each apply, edit every SNMPv3 device and enter its credentials again. Until you
do, its polls fail.

## Undo an import

An apply saves the previous configuration first and prints where. The file is on
the web UI host, in `config-backups` beside the web UI database. Import that file
to go back. It does not hold SNMPv3 credentials.

## When an import is refused

| Message | What to do |
|---|---|
| Missing MIB modules | Import the named modules, or use an archive that carries them. |
| Unsupported schema version | Use a file written by a compatible go-netmon version. |
| Validation problems | Fix every listed field in `config.json`. |
| A MIB source does not parse | The configuration is unchanged. Fix or remove the named module. |
| Safety export failed | Make `config-backups` writable by the web UI. |
