# Web UI engineering

> **Status: NORMATIVE** · Scope: `cmd/webui`, `internal/webui` · Last verified: 2026-12-27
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

A configuration file that does not load is a warning. Nothing in it is used: the
addresses then come from flags, the environment and the defaults, and there are no
alarm rules.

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
binary whose `index.html` is missing or empty does not start. Do not run a
formatter on `internal/webui/static/js/app.js`; see
[CONTRIBUTING.md](../../CONTRIBUTING.md#testing).

## Server construction

The routes are registered in `internal/webui/api/server.go`. A FIPS build
compiles `websocket_fips.go` in that directory in place of `websocket.go`.

`api.NewServer` takes an `api.Config` (`internal/webui/api/server.go`):

- `PollerClient` is an interface, so a test can substitute it. Without one, no
  device is pushed and status requests answer `503`.
- `Assets` may be nil, and then no pages are served.
- `ConfigBackupDir` defaults to a directory beside the record store.

`Start` listens and serves until its context ends, then allows 5 seconds for
the running requests to complete. It returns after that, and only then is the
storage closed.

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

Deleting a device, profile or MIB removes its join records. The join records are
found first, so a failed scan deletes nothing. A device and its records go in one
batch. A profile or a MIB is deleted key by key, the record first: a failure part way
can leave join records behind.

`-mib-catalog` is a second Pebble store. It must not be the poller's store,
which admits one process. `-mib-storage` holds the uploaded MIB files, and the
poller may read the same directory.

## Device semantics

- `poll_interval` is whole seconds, at least 1. Absent means the global default.
  Responses add `effective_poll_interval`.
- An interval shorter than SNMP timeout × (retries + 1) is accepted and reported
  in `warnings`.
- An update replaces the record, except for `created_at`, `enabled` and the
  credentials. An update that omits `poll_interval` returns the device to the
  default.
- An absent `enabled` means enabled on a create and unchanged on an update.
- An update that omits a credential, or sends it empty, keeps the stored one. A
  credential that the device's version and protocols do not use is dropped.
- An update that changes the address or the port must carry every credential the
  device uses. Otherwise it answers `400`.
- An absent `port` means 161, on an update too. For a device on another port, that
  is a change of port.
- `snmp_version` must be present. A FIPS build refuses a version or protocol it
  does not permit with `400`. No other check is made on its value on a write.
- Responses state whether each credential is set, never its value.

## Poller client

`internal/webui/client` makes up to 3 attempts and waits 100ms, then 200ms,
between them. A 4xx answer or a cancelled context is not retried.

- Registering a device the poller already holds (`409`) succeeds.
- Removing a device the poller does not hold (`404`) succeeds.
- Versions `v1`, `v2c` and `v3` are sent as `1`, `2c` and `3`.

## Fleet status

`GET /api/devices/status` makes one listing call to the poller, whatever the
fleet size, and the poller answers from in-memory worker state. It returns one row
per configured device, sorted by name. There is no sort parameter.

| Query parameter | Meaning |
| --- | --- |
| `limit`, `offset` | The page. Without `limit`, or with `limit=0`, the whole fleet is returned and `offset` is ignored. A negative or non-numeric value answers `400`. |
| `search` | Text to find in the name, address or state, without regard to case. |
| `state` | One device state. |

The body carries the page, `total` (devices matching the filters), `configured`
(the whole fleet) and `summary` (every device counted by state). The browser holds
only the rows it shows. Each viewer sets their own refresh interval, from 1 to 60
seconds, 30 by default.

| State | Meaning |
| --- | --- |
| `ok` | The last poll succeeded |
| `failing` | The device answers, but its last poll did not fully succeed |
| `unreachable` | No SNMP answer; the poller retries at a widening interval |
| `never_polled` | Registered, with no poll result yet |
| `not_registered` | Configured here, but not held by the poller |
| `disabled` | Switched off and not held by the poller |
| `unknown` | The status could not be read; the row says why |

## Live streaming at scale

The frames, the round rules and the limits are in [api.md](api.md). The hub is
`internal/webui/websocket`. What keeps its cost down:

- **Only the selected device.** A page subscribes to the device on screen, and
  leaving the device releases its subscriptions. The fleet overview uses no
  metric stream.
- **One query per round**, however many browsers subscribe to it.
- **Only what changed.** A client receives numbers only when the labels or values
  differ from the last ones it received. The timestamp is not compared, because
  Prometheus stamps an instant query with its evaluation time.
- **Every round is announced.** Unchanged queries are named in one
  `metrics_unchanged` frame per client. The browser replays the reading it holds,
  so charts keep advancing.
- **Change detection is per client.** A new subscriber gets a whole reading in the
  next round. A reading that cannot be delivered is sent whole in the next round
  that reads the query. A query on the slower rate may take one round more.
  An unchanged notice that cannot be delivered is not repeated.
- **A steady query is read less often** (`SteadyRoundsBeforeBackoff`), and returns
  to every round when its value moves or it gains a subscriber.
- **Disconnecting a client** visits only that client's subscriptions.

`webui.stream_interval` is one setting for all browsers. It does not follow a
device's poll interval, so Prometheus is queried several times per sample.

In the browser, a chart is built when its card scrolls into view or its first
sample arrives. A refresh updates rows in place.

| Test or benchmark | File |
| --- | --- |
| `TestFleetStatusHoldsUpAcrossManySessions`, `BenchmarkFleetStatus` | `internal/webui/api/fleet_status_scale_test.go` |
| `BenchmarkFleetStatusPayload` | `internal/webui/api/fleet_page_test.go` |
| `BenchmarkClientDisconnect` | `internal/webui/websocket/hub_scale_test.go` |
| `TestAMovingValueIsNeverDelayed`, `TestASettledValueIsAskedAboutLessOften` | `internal/webui/websocket/delta_test.go` |
| Frames, chart advance, subscription release, refresh | `test/e2e/tests/{delta-streaming,subscription-teardown,refresh-stability}.spec.ts` |

## Alarms

The `alarms` configuration rules are evaluated against Prometheus every 15
seconds. A rule whose query fails keeps its previous alarms and is counted as
unevaluated. See [alarms](../alarms/user.md).

## Timeout budget

A handler that outlives the connection's write deadline sends no response at
all: the client sees a closed socket. Each limit must therefore fit inside the
next. The values are in `internal/webui/api/timeouts.go`.

```
SNMPProbeTimeout x SNMPProbeAttempts <= SNMPProbeBudget   <= HandlerBudget < ServerWriteTimeout
PollerRequestTimeout                  < PollerSyncBudget  <= HandlerBudget < ServerWriteTimeout
PollerRequestTimeout                  < FleetStatusBudget <= HandlerBudget < ServerWriteTimeout
WalkBudget < WalkWriteTimeout < client.DefaultTimeout
```

| Constant | Value | Bounds |
| --- | --- | --- |
| `SNMPProbeTimeout` | 2s | One SNMP attempt |
| `SNMPProbeRetries` | 2 | Retries, giving 3 attempts |
| `SNMPProbeBudget` | 8s | A whole probe |
| `PollerRequestTimeout` | 3s | One call to the poller |
| `PollerSyncBudget` | 5s | An assignment push or a detach, with retries |
| `FleetStatusBudget` | 8s | A fleet status request |
| `HandlerBudget` | 10s | The upper limit for the budgets above. Also all pushes together when a profile is deleted, a MIB is added to it or removed from it, or its assignment of a MIB changes |
| `WalkBudget` | 50s | An SNMP walk (`snmp_walk.go`) |
| `WalkWriteTimeout` | 55s | The connection deadline of a walk |
| `client.DefaultTimeout` | 60s | A whole request of the Go client (`pkg/client`), unless `WithTimeout` changes it |
| `ServerWriteTimeout` | 15s | The connection's write deadline |
| `ServerReadTimeout` | 15s | Reading a request and its body |
| `ConfigImportBudget` | 10m | A configuration import |

The import and walk handlers replace the connection's deadline with their own
(`extendDeadlines` in `config.go`), so `ServerWriteTimeout` does not limit them. A walk
must end before the client gives up, so its two limits are below
`client.DefaultTimeout`. An import may take longer than that: a caller of the Go client
sets a longer timeout for a large one.

Two kinds of change do more than one thing within `HandlerBudget`:

- `handleCreateDevice` and `handleUpdateDevice` wait for the device's name and then call
  the poller. The wait and the calls share `HandlerBudget`, and the push has
  `PollerSyncBudget`.
- A profile change pushes to each device of the profile in turn. Each push has
  `PollerSyncBudget`, and `HandlerBudget` limits them together. A device whose turn comes
  after that is not pushed, and the log has a warning.

Prometheus queries time out after 10 seconds.

A probe of an unreachable device answers with a structured body:

| Outcome | Status | Body flag |
| --- | --- | --- |
| The device answered | 200 | `success` |
| The request was refused | 400 | `rejected` |
| The device stayed silent | 504 | `timed_out` |
| Any other failure | 502 | none |

## Errors

Handlers report errors as plain text. The probe and walk endpoints, the configuration
export and import (`ConfigErrorResponse` in `config.go`) and the FIPS `/ws` answer
report theirs as JSON.

The record store tells a missing record from a failed read
(`internal/webui/storage/errors.go`). A missing record or assignment is one of these
errors, matched with `errors.Is`, or an `*AssignmentNotFoundError`, matched with
`errors.As`:

| Error | Missing |
| --- | --- |
| `ErrDeviceNotFound` | Device |
| `ErrMIBNotFound` | MIB record |
| `ErrProfileNotFound` | Profile |
| `ErrMIBNotAssignedToDevice` | Direct assignment |
| `ErrMIBNotAssignedToProfile` | Profile assignment |
| `ErrProfileNotAssignedToDevice` | Profile given to a device |

Any other error is a failed read and keeps its cause. The handlers answer `404` for the
first and `500` for the second. [The API reference](../api/api.md#conventions) names the
one route that does not.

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

`make coverage-webui` writes an HTML coverage report. `TestTimeoutBudgetOrdering` pins the
budget's order, and `TestServerTimeoutsComeFromTheBudget` ties the listener to
it (`internal/webui/api/timeouts_test.go`).
