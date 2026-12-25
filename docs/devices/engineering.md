# Devices engineering

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

The web UI service stores devices and keeps the poller in step with them. Storage
is the source of truth. The poller holds registrations in memory only.

| Part | Location |
|---|---|
| HTTP handlers | `internal/webui/api/device.go` |
| Records | `internal/webui/storage/device.go` |
| Poller client | `internal/webui/client/poller_client.go` |
| Poller side | `internal/api/poller_control.go` |

Fields and status codes are in [api.md](../api/api.md#devices).

## Record rules

- Names are unique.
- `name`, `address` and `snmp_version` are required. The version's value and the
  credentials are not checked when the device is stored. The poller checks them when
  the device is registered.
- `port` defaults to 161 on create only.
- `poll_interval` is at least 1 second. An absent value inherits
  `global.default_poll_interval`.
- `enabled` is absent or true for a polled device.
- An update replaces the record, except `created_at` and an omitted `enabled`.
- Credentials are stored in clear text in the PebbleDB database.

## Synchronisation with the poller

| Event | Poller request | On failure |
|---|---|---|
| Create, enabled | `POST /api/poller/devices` | Logged. The device stays stored |
| Create, disabled | none | |
| Update, enabled | `PUT /api/poller/devices/{name}` | Logged. The update stays stored |
| Update, disabled | `DELETE /api/poller/devices/{name}` | Logged. The update stays stored |
| Delete | `DELETE /api/poller/devices/{name}`, before storage | `503`. The device is kept |
| Web UI start | `POST` for every enabled device | Logged |
| Poller start | Poller reads `GET /api/poller/config` when `WEBUI_URL` is set | See [startup sync](../startup-sync/engineering.md) |

- **Already registered is success.** The poller answers `409` for a name it already
  polls, and the client accepts it (`internal/webui/client/poller_client.go:190`).
- **Already gone is success.** On removal the client accepts `404`
  (`internal/webui/client/poller_client.go:248`).
- **Delete order.** The poller is detached first, within 5 seconds
  (`internal/webui/api/device.go:190`).
- **Retries.** The client makes 3 attempts, and does not retry a 4xx answer.
- **Version form.** Storage uses `v1`, `v2c`, `v3` and the poller `1`, `2c`, `3`.
  The client converts all three.

## Known gaps

- Renaming a device registers the new name and leaves the old one polling until the
  poller restarts.
- An API update without a port stores port 0, and the device is not polled until the
  poller restarts or a port is sent.
- Creating a device with a name already in use answers `500`, as do an update and a
  delete of an unknown ID.
- The startup sync does not convert `v1`, so the poller skips an SNMPv1 device until
  the web UI registers it.
- A device with no enabled MIB is registered with the poller's `default` built-in
  profile, so it is still polled.

## Tests

| File | Covers |
|---|---|
| `internal/webui/api/device_delete_test.go` | Delete order and failure |
| `internal/webui/api/device_enabled_test.go` | Enabled flag over the API |
| `internal/webui/client/already_registered_test.go` | `409` as success |
| `internal/webui/client/already_detached_test.go` | `404` as success |
| `internal/webui/client/enabled_test.go`, `poll_interval_test.go` | What is sent to the poller |
| `internal/webui/storage/device_test.go`, `enabled_test.go`, `poll_interval_test.go` | Record rules |
