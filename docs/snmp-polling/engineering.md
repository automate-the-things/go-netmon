# SNMP polling engineering

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

The poller (`cmd/go-netmon`, `internal/poller`, `internal/snmp`) polls each
registered device over SNMPv1, v2c or v3. Devices come from its
[configuration file](#configuration), the [startup sync](../startup-sync/engineering.md) and the
[poller control API](../api/api.md#poller-control-api).

## Workers

- One goroutine polls one device. Devices are polled in parallel, with no limit on
  how many run at once.
- The first poll runs at once. Each later poll waits the device's interval, or a
  longer [backoff](#backoff) while the device is unreachable.
- A name is owned by one worker at a time. Adding a live name returns
  `DeviceExistsError`. Adding a name that is being removed waits for the removal.
- Removing a device stops its worker, deletes its unreachable gauge, tells the
  exporter to forget it, closes its SNMP client and destroys its credentials. A
  poll still running then is discarded.
- Updating a device builds its new worker before the old one is removed. When that
  fails, or the request was canceled, the old device stays polled.
- Credentials are sealed in memory and opened only while a request runs.

## What a poll collects

| Device setting | Objects polled |
|---|---|
| `modules` set | The pollable objects of those modules, after `module_filters` |
| `modules` empty | The built-in poller profile named by `profile` |
| Nothing selected | `sysDescr`, `sysUpTime`, `sysName` |

Built-in profiles (`internal/mib/profiles/builtin.go`): `default`, `cisco-ios`,
`cisco-ios-with-tables`, `cisco-nexus`, `juniper-mx`, `arista-eos`,
`generic-router`, `generic-switch`, `interfaces-only`. These are not the MIB
profiles of the web UI. An unknown name fails the device's registration when
`modules` is empty. For a device in the configuration file, the poller does not
start.

- Scalars are read with GET, 25 at a time. A `tooBig` answer halves the batch.
  Any other error status loses the batch. On SNMPv1 one missing object is enough.
- Tables and columns are walked with GETBULK, or GETNEXT on SNMPv1.
- The rows of a failed walk are dropped. A walk ended by an SNMP error status is
  not seen as failed: its rows are kept and the poll succeeds.
- One failed operation does not stop the cycle. The poll reports the first error,
  and what was collected is exported.
- A module that fails to load is counted in
  `gonetmon_mib_module_load_failures_total` and skipped.

## Outcomes

| Outcome | Condition |
|---|---|
| Success | No operation failed |
| Failed | An operation failed, but the device answered something |
| Unreachable | The device answered nothing in the whole cycle. Also a failed poll |

An answer is any SNMP response, including an error status, `tooBig` (also when a smaller
GET sent after it failed), or some rows of a walk that later failed. A timeout, a refused
connection, and a host or network that cannot be reached (`no route to host`, `network is
unreachable`, `host is down`) are not an answer (`internal/snmp/reachable.go`). An SNMP
client that cannot be built counts as no answer. Any other socket error during a request
and a failure to open the credentials for a request are counted as an answer.

### Abandoning a silent device

A cycle is abandoned when all of these hold (`internal/poller/reachability.go:64`):

- nothing has answered in this cycle;
- 3 operations in a row went unanswered;
- a direct GET of `sysUpTime.0` also went unanswered.

One answer at any point keeps the cycle going, so a device with one stuck subtree
keeps being collected.

### Backoff

An unreachable device is polled less often. The delay doubles from its own interval
up to 15 minutes, and is never shorter than the interval.

| Unreachable polls in a row | Delay with a 60 s interval |
|---|---|
| 1 | 60 s |
| 2 | 2 min |
| 3 | 4 min |
| 4 | 8 min |
| 5 or more | 15 min |

One answer resets the delay. A failed poll that got an answer does not back off.

## Status

`GET /api/poller/devices/{name}/status` returns the outcome, the failure count and
the next poll time. Fields are in
[api.md](../api/api.md#devicestatus). The web UI derives its
[fleet states](../api/api.md#device-status) from it.

## Metrics

| Metric | Type | Labels | Meaning |
|---|---|---|---|
| `gonetmon_polls_total` | counter | `device`, `status` | Polls finished. `status` is `success` or `error` |
| `gonetmon_poll_duration_seconds` | histogram | `device` | Time per successful poll |
| `gonetmon_device_unreachable` | gauge | `device` | 1 when the last poll got no answer, else 0. Removed with the device |
| `gonetmon_mib_module_load_failures_total` | counter | `device`, `module` | MIB modules that did not load |

Poll results pass through a channel of 100. A result that finds it full is dropped
from the status and from `gonetmon_polls_total`; device values are not affected.

Example alert:

```promql
gonetmon_device_unreachable == 1
```

## SNMP versions

| Version | Configuration value | Requires | FIPS build |
|---|---|---|---|
| SNMPv1 | `1` | `community` | refused |
| SNMPv2c | `2c` | `community` | refused |
| SNMPv3 | `3` | `username` | accepted, but `authPriv` fails at the first request |

A refused device is never polled, and a refused device in the configuration file
stops the poller from starting. See [FIPS 140-3](../fips/engineering.md).

The transport is UDP, port 161 unless the address carries one.

The SNMPv3 security level follows from the protocols (`internal/snmp/v3.go`):

| `auth_protocol` | `priv_protocol` | Level |
|---|---|---|
| none | none | noAuthNoPriv |
| set | none | authNoPriv |
| set | set | authPriv |
| none | set | refused |

A protocol without its password is refused.

| Kind | Every build | Non-FIPS builds only |
|---|---|---|
| Authentication | `SHA224`, `SHA256`, `SHA384`, `SHA512` | `SHA`, `MD5` |
| Privacy | `AES` (`AES128`), `AES192`, `AES256`, `AES192C`, `AES256C` | `DES` |

Names are case-insensitive. Empty or `NONE` turns the protocol off.

## Configuration

These keys are set in the configuration file only. No flag or environment
variable sets them. The address keys that have both are in
[deployment](../deployment/api.md#6-configuring-bind-and-target-addresses).

| Key | Default | Meaning |
|---|---|---|
| `global.default_poll_interval` | `60` | Seconds, for a device with no interval of its own |
| `global.snmp_timeout` | `10` | Seconds to wait for one attempt |
| `global.snmp_retries` | `3` | Retries after the first attempt. `0` becomes `3` |
| `global.max_workers` | `10` | Validated, but not used |

Device keys: `name`, `address`, `snmp_version`, `community`, `username`,
`auth_protocol`, `auth_password`, `priv_protocol`, `priv_password`,
`poll_interval` (0 uses the default), `profile`, `modules`, `enabled`, `tags`,
`module_filters`. `enabled` has no default: a file entry without it is not polled.

A filter has `include_oids`, `exclude_oids`, `include_names`, `exclude_names` and
`max_oids`. The patterns are regular expressions, and an exclude wins over an
include. A pattern that does not compile is ignored without a message.

One request to a silent device costs `snmp_timeout x (snmp_retries + 1)`.
See [the timeout budget](../web-ui/engineering.md#timeout-budget).

## Errors

| Type (`internal/poller/errors.go`) | Meaning |
|---|---|
| `UnreachableError` | The device answered nothing. Carries attempts made and operations skipped |
| `ClientError` | The SNMP client could not be built |
| `IntervalError` | The poll interval is not positive |
| `DeviceExistsError` | The name is already being polled |

## Tests

| File in `internal/poller` | Covers |
|---|---|
| `unreachable_test.go` | Abandoning a silent device; collecting from a partly answering one |
| `reachability_test.go` | Thresholds and backoff |
| `lifecycle_test.go`, `device_exists_test.go` | Add, remove and name ownership |
| `config_sync_test.go` | Startup sync |
