# SNMP credentials architecture

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

Where go-netmon holds SNMP credentials, and where they are in clear text. The
credentials are the v1/v2c community and the SNMPv3 authentication and privacy
passphrases. The SNMPv3 username and the protocol names are not treated as
secrets.

## Coverage

| Location | State |
|---|---|
| Poller memory, between requests | sealed with go-enclave |
| Poller memory, during a request | clear text in the SNMP connection |
| Poller configuration after a device's worker starts | blanked |
| Poller control API responses | not included |
| Web UI and CLI memory | clear text |
| Web UI API responses | not included on the device routes; clear text on some others, see [below](#web-ui-api) |
| Pebble database and `config.yaml` | clear text |
| Exported configuration files | clear-text community; file mode 0600 from `netmon config export` |
| Backups | clear text, because they copy the database and the configuration |
| Traffic between browser, web UI, CLI and poller | plain HTTP; go-netmon has no TLS |

Protection covers the poller process only. The API and at-rest gaps are tracked
in [#1](https://github.com/jeremyhahn/go-netmon/issues/1).

## Poller data flow

```
config.yaml or control API -> worker seals each secret -> clear-text fields blanked
request -> open secrets -> set on the connection -> send -> wipe
device removed or poller stopped -> sealed secrets destroyed
```

1. The poller builds one worker per device. The worker seals each secret
   (`internal/poller/poller.go:362`), and the poller blanks the secrets in its
   configuration (`poller.go:243`).
2. Each request opens the secrets, sets them on the SNMP connection, sends, and
   wipes the connection before it returns (`internal/snmp/client.go:125`). A
   table walk is one request, so the secrets are open for the whole walk.
3. The SNMPv3 keys are derived again for each request. The SNMP library's
   process-wide passphrase cache is disabled
   (`internal/snmp/credentials.go:13`).
4. When a device is removed or the poller stops, its sealed secrets are
   destroyed. A later request fails and sends nothing.

A sealed secret is encrypted on the heap. Its key is in locked memory, which the
kernel does not swap. An opened secret is decrypted into locked memory first.
When locked memory is too small, sealing fails and the device is not polled:
there is no clear-text fallback. The limit and its sizing are in
[deployment/user.md](../deployment/user.md).

## Web UI API

Some routes still return SNMP credentials in clear text to any client that can
reach the web UI, among them these. There is no authentication.

| Route | Returns |
|---|---|
| `GET /api/poller/config` | `community`, `auth_password`, `priv_password` of every device |
| `GET /api/config/export` | `community` |

`POST /api/config/import` returns no credential. Its plan marks a community that
changes as `redacted` and leaves out the old and the new value
(`internal/webui/storage/config_plan.go`).

Device create and update requests, `/api/snmp/test` and `/api/snmp/walk` accept
credentials in the request.

On the device routes, `/api/devices` and `/api/devices/{id}`, credentials are
write-only (`internal/webui/api/device_credentials.go`):

- A response states whether each credential is set (`community_set`,
  `auth_password_set`, `priv_password_set`), never its value.
- An update that omits a credential, or sends it empty, keeps the stored one.
- A credential that the device's version and protocols do not use is dropped.
- An update that changes the address or the port must carry every credential the
  device uses. Otherwise a client could have the stored ones sent to a host of
  its choice.

## What it does not do

- It does not protect against a client on the network: see
  [security posture](../deployment/architecture.md#6-security-posture).
- It does not wipe Go strings. A credential decoded from YAML or from a request
  body stays on the heap until the garbage collector reclaims it.
- It does not lock derived SNMPv3 keys in memory. They are ordinary heap, wiped
  after the request.
- It does not use a hardware key store. The sealing key is held in software.
