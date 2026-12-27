# Startup configuration sync

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

The poller (`go-netmon`) can read its devices and MIB modules from the web UI
when it starts. The sync runs once. Changes made in the web UI afterwards reach a
running poller through the poller's control API (`syncDeviceWithPoller` in
`internal/webui/api/device.go`).

Setup and troubleshooting are in [user.md](user.md), the endpoint in
[api.md](api.md).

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

The sync sends MIB module names, not files. The poller must see the uploaded
files in `MIB_UPLOADED_PATH`, by default `/app/data/uploaded`.

## Order at start

1. The poller reads `WEBUI_URL`, loads its configuration, and builds the MIB
   loader, the Prometheus exporter, the logger and the poller.
2. `syncConfigurationFromWebUI` (`cmd/go-netmon/main.go`) fetches the
   configuration and applies it. Each synced device is polled from the moment it
   is added.
3. `Poller.Start` starts the enabled devices of the local file. It skips, and logs,
   a name that is already polled.

The control API, with `/health`, and the metrics endpoint open after the sync
ends. When the web UI does not answer, that is after all 5 attempts.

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
module that cannot be loaded is logged as `Warning: failed to load MIB module`, and
the rest continue. A device is skipped, and the rest continue, when:

| Case | Logged |
|---|---|
| `enabled` is false | `Skipping disabled device` |
| It fails validation | `Warning: invalid device configuration` |
| It cannot be added, for example because the name is taken | `Warning: failed to add device` |

- `snmp_version` `v1`, `v2c` and `v3` become `1`, `2c` and `3`. A FIPS build refuses
  SNMPv1 and SNMPv2c, so such a device is skipped there.
- A device with no enabled module is polled with the poller's built-in profile
  named by `profile`, or `default` when that is empty. A name that is not a
  built-in profile cannot be added, and the device is skipped.

`ConfigResponse.ToConfig` builds a whole `config.Config` from a response. Only
tests call it.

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
Added device router1 (address: 203.0.113.1, profile: cisco)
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

## Tests

`make test-poller` runs `internal/poller/config_sync_test.go`: client defaults, a
successful sync, retry on error, context cancellation, retries exhausted,
conversion to `config.Config`, applying devices, skipping disabled devices and
rejecting an invalid device.
