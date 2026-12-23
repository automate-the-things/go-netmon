# Walking a device

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

`netmon device walk` asks a device what it exposes. It answers two questions:

* **Is this MIB worth importing?** A module the device does not implement
  produces nothing, however correct the file is.
* **Why is this object empty?** A device answering `NoSuchObject` looks exactly
  like the poller never asking for it.

The walk runs on the server with the credentials stored for the device.

## Usage

```
netmon device walk <device> [oid]
```

`snmpwalk` is an alias for `walk`. Giving the OID both ways with different values
is an error.

```
$ netmon device walk bastion 1.3.6.1.4.1.21317.1.3.1.13.1.9
OID                                    NAME         MODULE         TYPE         VALUE
1.3.6.1.4.1.21317.1.3.1.13.1.9.1.0     PSU1Status   KNGeneric-MIB  OctetString  PSU1 is on
1.3.6.1.4.1.21317.1.3.1.13.1.9.2.0     PSU2Status   KNGeneric-MIB  OctetString  PSU2 is abnormal, please check the device
1.3.6.1.4.1.21317.1.3.1.13.1.9.3.0     fanSpeed     KNGeneric-MIB  OctetString  Fan speed detection is disabled
1.3.6.1.4.1.21317.1.3.1.13.1.9.4.0     temperature  KNGeneric-MIB  OctetString  Temperature detection is disabled

4 objects under 1.3.6.1.4.1.21317.1.3.1.13.1.9 in 12ms
```

| Flag | Meaning |
|---|---|
| `--oid` | the subtree, as an alternative to the positional argument |
| `--limit` | stop after this many objects (default 500, maximum 20000) |
| `--named` | show only objects an imported MIB describes (the object count still reports everything the device answered, with `(N shown)` beside it) |
| `--json` | the whole result as JSON |

The OID defaults to `1.3.6.1`, everything the device exposes. A leading dot is
accepted.

`NAME` and `MODULE` are filled in from the imported MIBs where they are known and
left as a dash where they are not. A row with more than 24 index numbers is not
named. Walk first, then find the MIB for what you
saw.

## Reading the result

**Objects listed** — the device implements them. Anything with a name is already
understood by an imported MIB and can be polled today.

**Nothing listed** — a successful walk with no objects. Usually the device does not
implement that subtree, and a MIB rooted there will produce no metrics. An agent
that answers with an SNMP error looks the same:

```
$ netmon device walk bastion 1.3.6.1.2.1.2.2
bastion (198.51.100.14) answered nothing under 1.3.6.1.2.1.2.2.

The device does not implement anything in that subtree, so a MIB
rooted there would produce no metrics.
```

This is a result, not an error, and the command exits zero.

**A device that did not answer at all** is a failure and exits non-zero, naming
the device and the reason.

**Stopped at the limit** — the subtree continues past the cap. Raise `--limit`.
The objects already read are good.

## Sizing a walk

The default limit of 500 suits a survey. The server never returns more than 20000
objects.

A walk must finish within about 15 seconds. After that the server closes the
connection and the command fails without a result. A core router holds tens of
thousands of objects, so walk one subtree at a time:

```
netmon device walk core-01 1.3.6.1.2.1.2.2                # the interface table
netmon device walk core-01 1.3.6.1.2.1.2.2 --limit 5000   # on a large device
```

## The HTTP API

```
GET  /api/devices/{id}/walk?oid=<root>&limit=<n>
POST /api/snmp/walk          {"address": "...", "snmp_version": "...", "oid": "..."}
```

The `POST` form walks an address that is not a registered device. It requires
`snmp_version`, and takes the credential fields of `POST /api/snmp/test` and
`limit`. Both forms answer the same body. A `limit` above 20000 is lowered to
20000, not refused.

| Status | Meaning |
|---|---|
| `400` | the request was refused |
| `404` | no registered device has that id (`GET` only) |
| `504` | the device did not answer, or stopped answering during the walk |
| `502` | any other failure |

The fields are in the [HTTP API reference](../api/api.md#snmp-test-and-walk).

The API has no authentication, so anyone who reaches it can make the server send
SNMP traffic. See
[security posture](../deployment/architecture.md#6-security-posture).
