# Startup configuration endpoint

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

The endpoint the poller reads once at start. How it applies the answer is in
[engineering.md](engineering.md).

## Endpoint

`GET /api/poller/config` is handled by `handleGetPollerConfig` in
`internal/webui/api/poller_config.go`. It lists every device in the web UI's
storage and every MIB the web UI knows.

- A device whose configuration cannot be built is left out, with a warning in the
  web UI's log.
- When the MIBs cannot be listed, the answer is still `200`, with an
  empty `mib_modules` list.
- When the devices cannot be listed, the answer is `500`.

**Response:** `200 OK`

```json
{
  "devices": [
    {
      "name": "router1",
      "address": "203.0.113.1",
      "snmp_version": "v2c",
      "community": "public",
      "poll_interval": 30,
      "enabled": true,
      "profile": "cisco",
      "modules": ["IF-MIB", "CISCO-IF-MIB"],
      "module_filters": {
        "IF-MIB": { "include_names": ["^if"], "max_oids": 100 }
      },
      "tags": { "source": "webui" }
    }
  ],
  "mib_modules": [
    { "name": "IF-MIB", "enabled": true }
  ],
  "version": 1730000000
}
```

**Device fields:**

- `name`: unique device name
- `address`: host, with `:port` appended unless the port is 0 or 161
- `snmp_version`: the web UI's value (`v1`, `v2c` or `v3`); the poller converts `v2c` and `v3` to `2c` and `3`, but not `v1`
- `community`: SNMP v1/v2c community string
- `username`, `auth_protocol`, `auth_password`, `priv_protocol`, `priv_password`: SNMPv3 credentials, omitted when empty
- `poll_interval`: the device's own interval in seconds; 0 when it inherits, and the poller then applies `global.default_poll_interval`
- `enabled`: the device's stored flag, true when it was never set; the poller skips a device sent with `false`
- `profile`: name of the first assigned MIB profile, or empty
- `modules`: the modules the device's assignments leave enabled; a paused MIB is not there
- `module_filters`: per-module `include_oids`, `exclude_oids`, `include_names`, `exclude_names` and `max_oids`; a module with no entry is polled in full
- `tags`: `{"source": "webui"}`. Tags become Prometheus labels, so only values that are stable for the life of the device belong in them

**MIB module fields:** `name`, `enabled` (always `true`) and `oids` (omitted; the
OIDs come from the poller's own MIB parser).

**`version`:** Unix time at which the response was built.
