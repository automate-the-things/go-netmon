# Managing devices

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

Adding, changing and removing SNMP devices in the web UI and with the CLI.

## Add a device

In the web UI, open the device form and fill in the name, address and SNMP version.
Enter a community for SNMPv1 or v2c, or a user, protocols and passwords for SNMPv3.

With the CLI:

```bash
netmon device test --address 198.51.100.10 --community public
netmon device add --name router-1 --address 198.51.100.10 --community public
netmon device mib add router-1 IF-MIB
```

For SNMPv3, pass the passwords in the environment:

```bash
export NETMON_AUTH_PASSWORD='<auth password>'
export NETMON_PRIV_PASSWORD='<privacy password>'
netmon device add --name router-2 --address 198.51.100.11 --version 3 \
    --username monitor --auth-protocol SHA256 --priv-protocol AES
```

The CLI takes the authentication protocols `SHA`, `SHA224`, `SHA256`, `SHA384`,
`SHA512` and `MD5`, and the privacy protocols `AES`, `AES192`, `AES192C`, `AES256`,
`AES256C` and `DES`. The
web UI form offers only `SHA`, `MD5`, `AES` and `DES`.

A FIPS build refuses SNMPv1, SNMPv2c, `SHA`, `MD5` and `DES`. Use the CLI to add a
device with authentication there.

The device is stored even when the poller cannot be reached. Check that polling
started with `netmon device status router-1`.

## Pause and resume polling

In the web UI, edit the device, change **Polled** and save. A device that is not
polled keeps its settings and assignments. The CLI has no flag for this.

## Change a device

```bash
netmon device update router-1 --community newsecret
netmon device update router-1 --poll-interval 300
```

A community or password that you do not enter stays as it is, in the CLI and in the web
UI form. go-netmon shows whether one is set, never its value.

To change the address or the port, enter the community or the SNMPv3 passwords again:

```bash
netmon device update router-1 --address 198.51.100.20 --community public
```

Prefer the CLI when a device has its own poll interval: saving the web UI form resets it
to the default.

You can rename a device. The poller stops polling the old name and starts polling the
new one. If the poller cannot be reached during the rename, the new name is still saved,
but the poller can go on polling the old name until it restarts.

## Remove a device

```bash
netmon device delete router-1 --force
```

Polling stops first, then the device is removed. If the poller cannot be reached the
delete fails and the device is kept. Try again when the poller is up.

## When a device shows no data

| State | What to check |
|---|---|
| Unreachable | Address, port, firewall, community or SNMPv3 settings |
| Failing | The last error in `netmon device status router-1` |
| Not registered | The poller refused the device or was down. Save the device again |
| Disabled | Turn on **Polled** |

An unreachable device is retried less often, up to every 15 minutes. It returns to
its normal interval after one answer.
