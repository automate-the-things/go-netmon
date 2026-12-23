# Web UI engineering

> **Status: NORMATIVE** · Scope: `cmd/webui`, `internal/webui` · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

## Configuration

| Flag | Config key | Environment | Default |
| --- | --- | --- | --- |
| `-listen` | `webui.listen_address` | `NETMON_WEBUI_LISTEN_ADDRESS` | `:8080` |
| `-prometheus` | `webui.prometheus_url` | `NETMON_WEBUI_PROMETHEUS_URL` | `http://localhost:9091` |
| `-poller` | `webui.poller_url` | `NETMON_WEBUI_POLLER_URL` | `http://localhost:9080` |
| `-db` | none | none | `data/webui` |
| `-mib-storage` | none | none | `data/mibs` |
| `-mib-catalog` | none | none | `data/mib.db` |
| none | `webui.stream_interval` (seconds) | none | `5` |

For the three addresses a flag wins over the environment, the environment over
the file, and the file over the default. An empty value counts as unset. The
defaults are in `internal/config/addresses.go`.

A configuration file that does not load is a warning, and defaults are used.

## Startup

1. Load the configuration and open the stores.
2. Load the stored MIBs. Only changed files are parsed again.
3. Register the stored devices with the poller.
4. Start the metric catalog refresh and the alarm evaluator.
5. Bind the listener, then report readiness to systemd.

`SIGHUP` reloads the alarm rules only. An invalid file leaves the running rules
in place. Readiness and progress are covered in
[restart and startup](../deployment/user.md).

The static files are compiled into the binary (`internal/webui/assets.go`). A
binary whose `index.html` is missing or empty does not start.

## Server construction

`api.NewServer` takes an `api.Config` (`internal/webui/api/server.go`):

- `PollerClient` is an interface, so a test can substitute it. Without one, no
  device is pushed and status requests answer `503`.
- `Assets` may be nil, and then no pages are served.
- `ConfigBackupDir` defaults to a directory beside the record store.

`Start` listens and serves until its context ends, then allows 5 seconds for
shutdown.

## Persistence

Records are JSON values in a Pebble store at `-db`. One process may open the
directory. The key layout is in `internal/webui/storage/storage.go`; ids are
zero-padded to 20 digits.

| Key | Content |
| --- | --- |
| `dev:<id>` | Device |
| `prof:<id>` | Profile |
| `mib:<id>` | MIB record; the parsed objects are in the MIB catalog |
| `dev-mib:<device>:<mib>` | Direct assignment, with its enable state and filters |
| `prof-mib:<profile>:<mib>` | Profile assignment, with its enable state and filters |
| `dev-prof:<device>:<profile>` | Profile given to a device |
| `idx:<kind>:<name>` | Name to id |
| `counter:<kind>` | Id allocator |

Deleting a device, profile or MIB removes its join records.

`-mib-catalog` is a second Pebble store. It must not be the poller's store,
which admits one process. `-mib-storage` holds the uploaded MIB files, and the
poller may read the same directory.

## Device semantics

- `poll_interval` is whole seconds, at least 1. Absent means the global default.
  Responses add `effective_poll_interval`.
- An interval shorter than SNMP timeout × (retries + 1) is accepted and reported
  in `warnings`.
- An update replaces the record. An update that omits `poll_interval` therefore
  returns the device to the default.
- `enabled` is the exception: absent means enabled on a create and unchanged on
  an update.
- `snmp_version` must be present. Its value is not checked on a write.
- `port` defaults to 161.

## Poller client

`internal/webui/client` makes up to 3 attempts and waits 100ms, then 200ms,
between them. A 4xx answer or a cancelled context is not retried.

- Registering a device the poller already holds (`409`) succeeds.
- Removing a device the poller does not hold (`404`) succeeds.
- Versions `v1`, `v2c` and `v3` are sent as `1`, `2c` and `3`.

## Fleet status

Fleet status makes one listing call to the poller, whatever the fleet size, and
returns one row per configured device sorted by name.

| State | Meaning |
| --- | --- |
| `ok` | The last poll succeeded |
| `failing` | The device answers, but its last poll did not fully succeed |
| `unreachable` | No SNMP answer; the poller retries at a widening interval |
| `never_polled` | Registered, with no poll result yet |
| `not_registered` | Configured here, but not held by the poller |
| `disabled` | Switched off and not held by the poller |
| `unknown` | The status could not be read; the row says why |

## Alarms

The `alarms` configuration rules are evaluated against Prometheus every 15
seconds. A rule whose query fails keeps its previous alarms and is counted as
unevaluated. See [alarms](../operations/alarms.md).

## Timeout budget

A handler that outlives the connection's write deadline sends no response at
all: the client sees a closed socket. Each limit must therefore fit inside the
next. The values are in `internal/webui/api/timeouts.go`.

```
SNMPProbeTimeout x SNMPProbeAttempts <= SNMPProbeBudget   <= HandlerBudget < ServerWriteTimeout
PollerRequestTimeout                  < PollerSyncBudget  <= HandlerBudget < ServerWriteTimeout
PollerRequestTimeout                  < FleetStatusBudget <= HandlerBudget < ServerWriteTimeout
```

| Constant | Value | Bounds |
| --- | --- | --- |
| `SNMPProbeTimeout` | 2s | One SNMP attempt |
| `SNMPProbeRetries` | 2 | Retries, giving 3 attempts |
| `SNMPProbeBudget` | 8s | A whole probe |
| `PollerRequestTimeout` | 3s | One call to the poller |
| `PollerSyncBudget` | 5s | An assignment push or a detach, with retries |
| `FleetStatusBudget` | 8s | A fleet status request |
| `HandlerBudget` | 10s | All outbound work of one handler |
| `ServerWriteTimeout` | 15s | The connection's write deadline |
| `ServerReadTimeout` | 15s | Reading a request and its body |
| `ConfigImportBudget` | 10m | A configuration import |

The import handler extends its own connection deadline, so it sits outside the
chain. The create and update handlers push on the request context, without
`PollerSyncBudget`. Prometheus queries time out after 10 seconds.

A probe of an unreachable device answers with a structured body:

| Outcome | Status | Body flag |
| --- | --- | --- |
| The device answered | 200 | `success` |
| The request was refused | 400 | `rejected` |
| The device stayed silent | 504 | `timed_out` |
| Any other failure | 502 | none |

## Errors

Handlers report errors as plain text. The probe endpoints and the FIPS `/ws`
answer are JSON.

## Limits

| Limit | Value |
| --- | --- |
| MIB upload | 10 MB |
| Configuration bundle, compressed | 64 MB |
| Configuration bundle, unpacked | 256 MB, and 10 MB per file |

## Tests

| Target | Covers |
| --- | --- |
| `make test-webui` | All packages |
| `make test-webui-api` | Server and handlers |
| `make test-webui-client` | Poller client |
| `make test-webui-storage` | Record store |
| `make test-webui-websocket` | Hub and frame protocol |

`make coverage-webui` reports coverage. `TestTimeoutBudgetOrdering` pins the
budget's order, and `TestServerTimeoutsComeFromTheBudget` ties the listener to
it (`internal/webui/api/timeouts_test.go`).
