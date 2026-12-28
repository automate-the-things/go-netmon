# Devices engineering

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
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
- `name`, `address` and `snmp_version` are required.
- `snmp_version` is one of `1`, `2c`, `3`, `v1`, `v2c`, `v3`. Case and surrounding
  space are ignored, and the lower-case form is stored. Any other value answers `400`.
- A FIPS build answers `400` to a version or protocol it does not permit
  (`internal/snmppolicy`). Nothing else about the credentials is checked when the
  device is stored. The poller checks them when the device is registered.
- `port` defaults to 161, on an update too. An update without a port moves a device
  on another port to 161.
- `poll_interval` is at least 1 second. An absent value inherits
  `global.default_poll_interval`.
- `enabled` is absent or true for a polled device.
- An update replaces the record, except `created_at`, an omitted `enabled` and
  omitted credentials. A credential the resulting version and protocols do not use
  is dropped.
- An update that changes the address or the port must carry every credential the
  device uses. Otherwise it answers `400`
  (`internal/webui/api/device_credentials.go`).
- Responses state whether each credential is set, never its value.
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
  (`internal/webui/api/device.go:187`).
- **Retries.** The client makes 3 attempts, and does not retry a 4xx answer.
- **Version form.** Storage uses `v1`, `v2c`, `v3` and the poller `1`, `2c`, `3`.
  The client converts all three.

## Known gaps

- Renaming a device removes the old name from the poller, then registers the new one. A
  failed removal is only logged, and leaves the old name polling until the poller
  restarts.
- Creating a device with a name already in use answers `500`, as do an update and a
  delete of an unknown ID.
- A device with no enabled MIB is registered with the poller's `default` built-in
  profile, so it is still polled.

## Tests

| File | Covers |
|---|---|
| `internal/webui/api/device_delete_test.go` | Delete order and failure |
| `internal/webui/api/device_enabled_test.go` | Enabled flag over the API |
| `internal/webui/api/device_credentials_test.go` | Kept and dropped credentials, and what a response states |
| `internal/webui/client/already_registered_test.go` | `409` as success |
| `internal/webui/client/already_detached_test.go` | `404` as success |
| `internal/webui/client/enabled_test.go`, `poll_interval_test.go` | What is sent to the poller |
| `internal/webui/storage/device_test.go`, `enabled_test.go`, `poll_interval_test.go` | Record rules |
