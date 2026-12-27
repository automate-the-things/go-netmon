# Startup configuration sync

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

The poller (`go-netmon`) can read its devices and MIB modules from the web UI
when it starts. The sync runs once. Changes made in the web UI afterwards reach a
running poller through the poller's control API (`syncDeviceWithPoller` in
`internal/webui/api/device.go`).

## Enable it

Set `WEBUI_URL` in the poller's environment:

```bash
# Docker Compose
environment:
  - WEBUI_URL=http://webui:8080

# Command line
export WEBUI_URL=http://webui:8080
./go-netmon
```

There is no configuration key or flag for it. Without `WEBUI_URL` the poller does
not contact the web UI.

## What the poller polls

| Setting | Source |
|---|---|
| Global, Prometheus, API, metrics, MIB and logging settings | the local configuration file |
| Devices | the web UI's devices, and also every enabled device in the local file |
| MIB modules | the local file and the web UI |

The local `devices` list is not replaced. Keep it empty (`devices: []`, as in
`deploy/config.yaml`) when the web UI holds the devices. A device named in both
places is polled once, with the web UI's settings.

If the sync fails, only the local devices are polled.

## Order at start

1. The poller reads `WEBUI_URL`, loads its configuration, and builds the MIB
   loader, the Prometheus exporter, the logger and the poller.
2. `syncConfigurationFromWebUI` (`cmd/go-netmon/main.go`) fetches the
   configuration and applies it. Each synced device is polled from the moment it
   is added.
3. `Poller.Start` starts the enabled devices of the local file. It skips, and logs,
   a name that is already polled.

## Client

`internal/poller/config_sync.go`:

```go
func NewConfigSyncClient(baseURL string, timeout time.Duration) *ConfigSyncClient
func (c *ConfigSyncClient) SyncConfiguration(ctx context.Context) (*ConfigResponse, error)
func ApplyConfiguration(ctx context.Context, p *Poller, syncedConfig *ConfigResponse) error
```

`SyncConfiguration` tries at most 5 times and waits 2s, 4s, 8s and 16s between
attempts. It stops at once when the context is canceled. Each request has a
timeout, 30 seconds when the caller passes 0.

`ApplyConfiguration` loads each enabled MIB module, then adds each device. A
device is skipped, and the rest continue, when:

| Case | Logged |
|---|---|
| `enabled` is false | `Skipping disabled device` |
| It fails validation | `Warning: invalid device configuration` |
| It cannot be added, for example because the name is taken | `Warning: failed to add device` |

- `snmp_version` `v2c` and `v3` become `2c` and `3`. `v1` is not converted, so an
  SNMPv1 device fails validation and is skipped. It is polled once the web UI
  registers it through the control API.
- A device with no enabled module is polled with the poller's built-in profile
  named by `profile`, or `default` when that is empty. A name that is not a
  built-in profile cannot be added, and the device is skipped.

`ConfigResponse.ToConfig` builds a whole `config.Config` from a response. Only
tests call it.

## Endpoint

`GET /api/poller/config` is handled by `handleGetPollerConfig` in
`internal/webui/api/poller_config.go`. It lists every device in the web UI's
storage and every MIB the web UI knows.

- A device whose configuration cannot be built is left out, with a warning in the
  web UI's log.
- When the MIBs cannot be listed, the answer is still `200`, with no
  `mib_modules`.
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

## Log lines

A successful sync logs, among other lines (timestamps trimmed):

```log
go-netmon v... (commit ..., built ...) - SNMP Monitoring Service
WebUI configuration sync enabled: http://webui:8080
Loaded configuration: monitoring 0 devices
Synchronizing configuration from WebUI: http://webui:8080
Starting configuration synchronization with WebUI at http://webui:8080
Successfully synchronized configuration: 3 devices, 5 MIB modules (version: 1730000000)
Applying synchronized configuration to poller...
Added device router1 (address: 203.0.113.1:161, profile: cisco)
Applied configuration from WebUI: 3 devices added, 0 failed, 0 disabled
No enabled devices to poll - poller will wait for devices to be added via API
Poller started successfully with 0 enabled devices
```

The `Successfully synchronized configuration` line counts what the web UI sent, and
the `Applied configuration` line what became of it.

The `Loaded configuration` line and the last two lines count the devices of the
local file only. They do not mean that the synced devices are missing.

While the web UI does not answer:

```log
Configuration sync attempt 1/5 failed, retrying in 2s: request failed: dial tcp: connection refused
Configuration sync attempt 2/5 failed, retrying in 4s: request failed: dial tcp: connection refused
```

After 5 failed attempts, 30 seconds of waiting plus the requests themselves:

```log
Warning: failed to sync configuration from WebUI: failed to fetch configuration: failed to sync configuration after 5 attempts: request failed: dial tcp: connection refused
Continuing with local configuration...
```

## Security

- Traffic between the poller and the web UI is plain HTTP, and the response
  carries SNMP community strings and SNMPv3 credentials in clear text.
- The endpoint has no authentication, like the rest of the web UI's API. The
  network is the access control; see
  [security posture](../deployment/architecture.md#6-security-posture).

## Troubleshooting

**The poller does not sync.** Check that `WEBUI_URL` is set in the poller's
environment and that the web UI answers from there:

```bash
curl http://webui:8080/api/poller/config
```

Then look for `Configuration sync attempt` in the poller's log.

**A device is not polled after the sync.** Look for the two warnings of
`ApplyConfiguration` in the poller's log. Then check the device's SNMP credentials
and the network path from the poller to the device.

## Tests

`make test-poller` runs `internal/poller/config_sync_test.go`: client defaults, a
successful sync, retry on error, context cancellation, retries exhausted,
conversion to `config.Config`, applying devices, skipping disabled devices and
rejecting an invalid device.
