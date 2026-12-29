# netmon CLI

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

This page covers every `netmon` command and flag (`cmd/netmon`, `internal/cli`).
`netmon` manages and monitors SNMP devices from the command line. It is a client
of the web UI service's [management API](../api/api.md), through the
[Go client](../api/sdk.md). A few API features have [no verb](#api-features-with-no-verb).

## Install

```bash
make build-cli      # produces ./bin/netmon
make install-cli    # installs to /usr/local/bin/netmon
```

## Connecting

```bash
export NETMON_SERVER=http://netmon.example.com:8080
netmon device list
```

The default server is `http://localhost:8081`. The web UI service listens on
`:8080` unless configured otherwise, and `docker-compose.yml` publishes it on
port 8082. Set `--server` or `NETMON_SERVER` to the address in use, for example
`http://localhost:8082` for the Compose stack.

## Global flags

| Flag | Type | Default | Purpose |
|---|---|---|---|
| `--server` | string | `http://localhost:8081` | Management API URL. Env `NETMON_SERVER` |
| `--json` | bool | `false` | Write JSON instead of tables |
| `--refresh` | float | `0` | Redraw every N seconds, minimum 0.1. `0` prints once |
| `--timeout` | duration | `1m` | Time limit for one command. For `mib import` it applies to each file, with `--refresh` to each redraw. `0` is no limit |
| `-v`, `--version` | bool | | Print the version and exit |
| `-h`, `--help` | bool | | Help for any command |

`--version` after `device add`, `device update` or `device test` is the SNMP version.

The server has its own limit: it closes a request that takes longer than about 15
seconds, whatever `--timeout` is. A device walk has 50 seconds and a configuration
import has 10 minutes.

## Exit status

| Code | Meaning |
|---|---|
| `0` | Success |
| `1` | Any error. The reason is on stderr as `Error: ...` |

- `netmon health` exits `1` when a service is down.
- `netmon device walk` exits `1` when the walk fails, also under `--json`.
- `profile show`, `device show` and `monitor <device>` exit `0` when a secondary lookup
  fails. Under `--json` that lookup is `null` and `mibs_error`, `devices_error`,
  `profiles_error` or `status_error` holds the reason.
- `netmon device test` exits `0` even when the probe fails. Read `success` under `--json`.

## Names and IDs

A device, profile or MIB argument is a name or a numeric ID. Names match
case-insensitively. A name that matches more than one record is refused.

## Command summary

In the tables below, *req* marks a required flag. Listing flags `--search`,
`--limit` and `--offset` are described under [Listings](#listings).

### device (aliases `devices`, `dev`)

| Command | Aliases | Flags |
|---|---|---|
| `device list` | `ls` | `--search`, `--limit` (0) |
| `device show <device>` | | |
| `device add` | | `--name` *req*, `--address` *req*, [SNMP flags](#snmp-flags), `--poll-interval` (0) |
| `device update <device>` | | `--name`, `--address`, SNMP flags, `--poll-interval` |
| `device delete <device>` | `rm`, `remove` | `--force` *req* |
| `device test [device]` | | `--address`, SNMP flags, `--snmp-timeout` (10) |
| `device walk <device> [oid]` | `snmpwalk` | `--oid`, `--limit` (0, the server's default), `--named` |
| `device status [device]` | | `--search`, `--limit` (0) |
| `device mib list <device>` | `ls` | `--search`, `--limit` (0) |
| `device mib add <device> <mib>...` | `assign` | |
| `device mib remove <device> <mib>...` | `rm` | |
| `device mib enable <device> <mib>...` | | `--yes` |
| `device mib disable <device> <mib>...` | | |
| `device mib filter <device> <mib>` | | [filter flags](#filters) |
| `device mib cost <device> <mib>` | `estimate` | |
| `device mib objects <device> <mib>` | `oids` | `--search`, `--limit` (50), `--offset`, `--polled-only` |
| `device profile list <device>` | `ls` | `--search`, `--limit` (0) |
| `device profile add <device> <profile>...` | `assign` | |
| `device profile remove <device> <profile>...` | `rm` | |

`device mib` also answers to `device mibs`, and `device profile` to `device profiles`.

### profile (alias `profiles`)

| Command | Aliases | Flags |
|---|---|---|
| `profile list` | `ls` | `--search`, `--limit` (0) |
| `profile show <profile>` | | |
| `profile create` | `add` | `--name` *req*, `--description` |
| `profile update <profile>` | | `--name`, `--description` |
| `profile delete <profile>` | `rm`, `remove` | `--force` *req* |
| `profile mib list <profile>` | `ls` | `--search`, `--limit` (0) |
| `profile mib add <profile> <mib>...` | `assign` | |
| `profile mib remove <profile> <mib>...` | `rm` | |
| `profile mib enable <profile> <mib>...` | | |
| `profile mib disable <profile> <mib>...` | | |
| `profile mib filter <profile> <mib>` | | filter flags |
| `profile devices <profile>` | `device` | `--search`, `--limit` (0) |

### mib (alias `mibs`)

| Command | Aliases | Flags |
|---|---|---|
| `mib list` | `ls` | `--available`, `--tag`, `--search`, `--limit` (50), `--offset` |
| `mib show <mib>` | | `--search`, `--limit` (50), `--offset`, `--pollable-only` |
| `mib objects <mib>` | `oids` | `--search`, `--limit` (50), `--offset`, `--pollable-only` |
| `mib tables <mib>` | `table` | `--search`, `--limit` (50) |
| `mib import <file>...` | | `--tags`, `--update` |
| `mib tags <mib>` | | `--set` *req* |
| `mib delete <mib>` | `rm`, `remove` | `--force` *req* |
| `mib validate <dir>...` | | `-q`, `--quiet` |

### Other commands

| Command | Aliases | Flags |
|---|---|---|
| `config export` | | `-o`/`--output`, `--document`, `--referenced-mibs` |
| `config import <file\|->` | | `--yes` |
| `metrics query <metric>` | | `--range` (`6h`), `--search`, `--limit` (50) |
| `metrics instant <promql>` | `now` | `--search`, `--limit` (50) |
| `metrics system <device>` | `sysinfo` | `--fields` |
| `monitor [device]` | `watch` | `--top` (20), `--raw` |
| `poller config` | `cfg` | |
| `poller tables` | `learned` | `--search`, `--limit` (50) |
| `health` | | |
| `version` | | |
| `completion bash\|zsh\|fish` | | |

`metrics` also answers to `metric`, and `profile mib` to `profile mibs`.

## Server health

```bash
netmon health || echo "a service is down"
netmon version
```

`health` reports the API, the poller and Prometheus as up, `down` or `unknown`.
`unknown` means nothing could probe the service: the poller cannot be probed when
there are no devices. Only `down` fails the command.

## Shell completion

```bash
netmon completion bash > /etc/bash_completion.d/netmon
netmon completion zsh  > "${fpath[1]}/_netmon"
netmon completion fish > ~/.config/fish/completions/netmon.fish
```

Device, profile and MIB arguments complete from the server. An unreachable server
gives no suggestions and no error.

## Live views

```bash
netmon monitor --refresh 2             # fleet
netmon monitor router-1 --refresh 2    # one device and its values
netmon device status --refresh 5
```

`--refresh` redraws a read-only command until Ctrl-C. A failed request prints an
error in the frame and refreshing continues. With `--json` each refresh writes
another document, errors go to stderr and the screen is not cleared. `health`,
`version`, `mib validate` and the commands that change something ignore `--refresh`,
as do `config export` and `config import`.

## Listings

| Flag | Meaning |
|---|---|
| `--search <text>` | Keep rows containing the text, case-insensitive |
| `--limit <n>` | Print at most `n` rows. `0` prints all |
| `--offset <n>` | Skip the first `n` matching rows |

Search is applied first, then offset and limit. Selections such as
`--pollable-only`, `--polled-only` and `--tag` are applied before search. A
negative value is refused before any request. A page past the end is an error.

A listing that holds rows back says so:

```
showing 50 of 293 objects; use --limit 0 for all
```

With `--offset` the line gives the range instead: `showing 51-100 of 293 objects`.

| Command | `--search` matches | Narrowed by |
|---|---|---|
| `mib list` | name, description, tags | server |
| `mib show`, `mib objects`, `device mib objects` | object name, OID, description | server |
| `mib tables` | table name, table OID, entry name, entry OID, index column | CLI |
| `metrics query` | metric name, labels | CLI |
| `metrics instant` | rendered `name{labels}` | CLI |
| `poller tables` | table name, entry OID, index names, source | CLI |
| `device list`, `profile devices` | name, address | CLI |
| `device status` | name, address, last error | CLI |
| `device mib list`, `profile mib list` | module name, description, tags | CLI |
| `device profile list`, `profile list` | name, description | CLI |

`--offset` exists only on the listings the server narrows.

## Devices

```bash
netmon device add --name router-1 --address 198.51.100.10 \
    --version 2c --community public --poll-interval 60
netmon device list --search router
netmon device show router-1
netmon device update router-1 --community newsecret
netmon device status
netmon device status router-1
netmon device delete router-1 --force
```

`device update` sends the stored record with only the given flags changed. The server
keeps the credentials you do not pass, except that a change of `--address` or `--port`
must pass every credential the device uses.

There is no flag to enable or disable a device. Use the web UI or the API.
`device show` prints whether each credential is set, never its value. It does not print
the enabled flag or the SNMPv3 user; `--json` does.

### SNMP flags

| Flag | Type | Default | Notes |
|---|---|---|---|
| `--version` | string | `2c` | `1`, `2c` or `3` |
| `--port` | int | `161` | |
| `--community` | string | `public` | SNMPv1 and v2c |
| `--username` | string | | SNMPv3 |
| `--auth-protocol` | string | | `SHA224`, `SHA256`, `SHA384`, `SHA512`. Non-FIPS poller and web UI builds also accept `SHA` and `MD5` |
| `--auth-password` | string | | Env `NETMON_AUTH_PASSWORD` |
| `--priv-protocol` | string | | `AES`, `AES192`, `AES256`, `AES192C`, `AES256C`. Non-FIPS builds also accept `DES` |
| `--priv-password` | string | | Env `NETMON_PRIV_PASSWORD` |

Prefer the environment variables. Password flags are visible in the process list.

### Testing and walking

```bash
netmon device test router-1                                     # stored credentials
netmon device test --address 198.51.100.11 --community public   # not configured yet
netmon device walk router-1 1.3.6.1.2.1.2 --limit 100 --named
```

With a device argument, `device test` uses the stored address and credentials and
ignores the address and SNMP flags.
`--snmp-timeout` limits the whole test of an `--address`, in seconds. The server allows
at most 8. With a device argument the flag is refused.

`device walk` works only on configured devices. The server returns 500 variables
unless `--limit` is set, at most 20000. A walk that takes longer than 50
seconds fails with a timeout, so narrow the OID on a slow device. See
[walking a device](../snmp-walk/user.md).

### Poll interval

```bash
netmon device update router-1 --poll-interval 300   # five minutes
netmon device update router-1 --poll-interval 0     # the poller's default
```

`--poll-interval 0` clears the device's own interval, and the device follows
`global.default_poll_interval`. A negative value is refused. Listings mark an
inherited interval:

```
ID  NAME      ADDRESS        PORT  VERSION  INTERVAL       ADDED
1   router-1  198.51.100.10  161   2c       5m0s           3 days ago
2   router-2  198.51.100.11  161   2c       30s (default)  3 days ago
```

Under `--json`, `poll_interval` is present only when the device has its own, and
`effective_poll_interval` is always the interval in force.

An interval shorter than the SNMP timeout budget, `snmp_timeout x (snmp_retries + 1)`,
is accepted with a warning. See [the timeout budget](../web-ui/engineering.md#timeout-budget).

### Assigning MIBs and profiles

A device polls the MIBs assigned to it and those of its profiles.

```bash
netmon device mib list router-1
netmon device mib add router-1 IF-MIB CISCO-PROCESS-MIB
netmon device mib remove router-1 IF-MIB
netmon device profile list router-1
netmon device profile add router-1 core-routers
netmon device profile remove router-1 core-routers
```

## Controlling what a MIB polls

Each assignment has an enabled flag and filters.

```bash
netmon device mib enable   router-1 IF-MIB
netmon device mib disable  router-1 CISCO-PROCESS-MIB
netmon device mib filter   router-1 IF-MIB --include-names '^ifHC(In|Out)Octets$'
netmon profile mib enable  core-routers IF-MIB
netmon profile mib disable core-routers CISCO-PROCESS-MIB
netmon profile mib filter  core-routers IF-MIB --max-oids 200
```

`disable` keeps the assignment and its filters. A device's own assignment wins
over one it inherits. Editing a profile's assignment reaches every device that
uses the profile.

### Filters

| Flag | Type | Default | Meaning |
|---|---|---|---|
| `--include-names` | string, repeatable | none | Poll only objects whose name matches |
| `--exclude-names` | string, repeatable | none | Never poll objects whose name matches |
| `--include-oids` | string, repeatable | none | Poll only objects whose OID matches |
| `--exclude-oids` | string, repeatable | none | Never poll objects whose OID matches |
| `--max-oids` | int | `0` | Most objects the MIB contributes. `0` is no cap |
| `--clear` | bool | off | Remove every filter. The enabled flag is kept |

- Patterns are Go regular expressions. Excludes win over includes.
- Each flag replaces the stored list for its field. Fields not named are kept.
- Repeat a flag to give several patterns. Patterns are not split on commas.
- `--clear` with other flags clears first, then applies them.
- A pattern that does not compile is refused before any request.

### Series cost

```bash
netmon device mib cost router-1 IF-MIB
```

A numeric table column costs one series per row. An enumerated column costs two,
its value and its text, but the estimate counts one. `cost` estimates the total
from the tables observed on the device. A `~` marks an estimate; a count confirmed
by Prometheus has none. The MIB does not have to be assigned.

`device mib enable` prints the same figure first. When the total exceeds 5000
series it refuses unless `--yes` is given. When no estimate is available it says so
and proceeds. Under `--json` neither the figure nor a missing estimate is
reported, but the refusal still applies.

`device mib add`, the profile commands and `config import` print no cost and are
not refused.

### Which objects are polled

```bash
netmon device mib objects router-1 IF-MIB --polled-only
```

```
Objects:
  OID                   NAME         TYPE       KIND    ACCESS         POLLED  SERIES  REASON
  1.3.6.1.2.1.2.2       ifTable      -          table   not-accessible yes     528     polled
  1.3.6.1.2.1.2.2.1.10  ifInOctets   Counter32  column  read-only      no      0       covered-by-table-walk
```

The reasons are `polled`, `covered-by-table-walk`, `not-accessible`,
`not-current`, `excluded-by-filter`, `not-included-by-filter`,
`capped-by-max-oids` and `module-disabled`.

- A column of a walked table is collected by the table's walk. To stop collecting
  a table, exclude the table, not its columns.
- The table row carries the whole table's series count.
- Objects are listed in poll order, which is the order `--max-oids` counts in.

## Profiles

```bash
netmon profile list
netmon profile create --name core-routers --description "Core routers"
netmon profile show core-routers
netmon profile update core-routers --description "All core routers"
netmon profile mib list core-routers
netmon profile mib add core-routers IF-MIB SNMPv2-MIB
netmon profile mib remove core-routers SNMPv2-MIB
netmon profile devices core-routers
netmon profile delete core-routers --force
```

Adding or removing a profile's MIB, or deleting the profile, updates every device on
the profile in the running poller. The command succeeds even when the poller cannot be
reached or does not answer within 10 seconds. The web UI service then logs a warning.

## MIBs

```bash
netmon mib list --search cisco
netmon mib list --available                 # only modules with data
netmon mib show IF-MIB --search octets
netmon mib objects IF-MIB --pollable-only --limit 0
netmon mib tables IF-MIB
netmon mib import vendor-mibs/*.my --tags cisco
netmon mib import vendor-mibs/*.my --update
netmon mib tags IF-MIB --set standard,interfaces
netmon mib validate vendor-mibs/ --quiet
netmon mib delete OLD-MIB --force
```

`import` uploads each file under its own `--timeout`. A file that fails is
reported and the rest continue. The command exits `1` if any file failed.

A module already imported is refused with a 409. `--update` refreshes it in place:

| Refreshed from the file | Kept |
|---|---|
| Objects and their metadata, object count, description | Module ID, assignments with their enabled flag and filters, tags |

Objects the module no longer defines are removed. A file that does not parse
changes nothing.

`validate` reads the `.mib`, `.my`, `.txt` and `.smi` files directly in each
directory, not in subdirectories. It does not contact the server and ignores
`--json`. Imports resolve only from the directories given.

| Result | Meaning | Exit `1` | With `--quiet` |
|---|---|---|---|
| `ok` | Loaded | no | hidden |
| `WARN` | Loaded, but some imports did not resolve | no | shown |
| `EMPTY` | Parsed but contributed nothing | yes | shown |
| `FAILED` | Did not load | yes | shown |
| `skip` | Not a MIB module | no | hidden |

## Monitoring

```bash
netmon monitor                      # one row per device
netmon monitor router-1             # status, then current values
netmon monitor router-1 --top 0     # every series
netmon monitor router-1 --raw       # stored metric names
```

Under `--json`, `--top` and `--raw` have no effect: every series is written with its
stored name.

The device view names each series from its MIB:

| Stored series | Shown as | Value |
|---|---|---|
| `snmp_ifInOctets{oid=".1.3.6.1.2.1.2.2.1.10.10"}` | `ifInOctets[10]` | `1107275976 octets` |
| `snmp_ifOperStatus{oid=".1.3.6.1.2.1.2.2.1.8.10"}` | `ifOperStatus[10]` | `up(1)` |
| `snmp_sysUpTime{oid=".1.3.6.1.2.1.1.3.0"}` | `sysUpTime` | `4d 6h 12m 3s` |

The brackets hold the row's index. An index of several columns names each one:
`ipAddressIfIndex[ipAddressAddrType=1,ipAddressAddr=203.0.113.218]`. An index that
cannot be decoded is shown as raw sub-identifiers. A series no loaded MIB explains
keeps its `name{labels}` form. See [metric naming](../metrics/engineering.md).

## Metrics

```bash
netmon metrics query snmp_ifHCInOctets --range 1d --search 'device="router-1"'
netmon metrics instant '{device="router-1"}' --search ifInOctets
netmon metrics system router-1 --fields sys_name,sys_descr
```

`--range` accepts `6h`, `1d`, `7d`, `30d` and `1y`.

## Poller

```bash
netmon poller config                       # configuration the poller reads at start
netmon poller tables --search ifTable      # tables learned from devices
```

`poller config` prints SNMP credentials in clear text under `--json`.

## Configuration

```bash
netmon config export --output netmon-config.tar.gz   # bundle with MIB sources
netmon config export --document                      # JSON document only
netmon config import netmon-config.tar.gz            # dry run
netmon config import netmon-config.tar.gz --yes      # apply
netmon config import - < netmon-config.tar.gz        # from stdin
```

- An import replaces the configuration: anything not in the file is deleted. The
  dry run prints the difference. Applying saves the previous configuration and prints its path.
- `--output` writes mode 0600. A bundle is not written to a terminal.
- An export carries SNMP communities in clear text. It does not carry SNMPv3
  settings. An import keeps those stored for a device of the same name; enter them
  again for a new SNMPv3 device.
- The request stops after `--timeout`, 1 minute by default. Give `--timeout 10m`
  for a large bundle.

See [Configuration Export and Import](../config-export-import/user.md).

## JSON output

```bash
netmon device status --json | jq -r '.items[] | select(.connected == false) | .name'
netmon mib objects IF-MIB --limit 0 --json | jq -r '.items[] | select(.pollable) | .name'
```

A listing is:

```json
{"total": 293, "matched": 40, "shown": 3, "truncated": true, "limit": 3, "search": "octets", "items": []}
```

| Field | Meaning |
|---|---|
| `total` | Rows before any narrowing |
| `matched` | Rows kept by search and selections |
| `shown` | Rows in `items` |
| `truncated` | Whether matching rows were held back |
| `offset` | Rows skipped. Present only past the first page |

- `device show`, `device status <device>` and `mib show` return a single document.
- `mib show`, `device mib objects` and `device mib list` carry the counts under `listing`.
- `monitor` without a device returns a bare array.
- A change returns one record, or an array for several: `{"action", "kind", "ref", "id"?, "note"?}`.
  The exceptions are:

| Command | Returns |
|---|---|
| `device add`, `device update` | the device |
| `profile create`, `profile update` | the profile |
| `device mib filter`, `profile mib filter` | the stored assignment |
| `mib tags` | the change record with `tags` |
| `mib import` | an array of `{"file", "action"?, "mib"?, "error"?}` |
| `config import` | the import report |

## Value formatting

`internal/mib.FormatValue` renders values for the CLI, the web UI and the exporter.

| Kind | Raw value | Rendered |
|---|---|---|
| Enumeration | `1` | `up(1)`. A number the MIB does not define renders as `unknown(9)` |
| TimeTicks | `109427307` | `12d 15h 57m 53s` |
| `PhysAddress` (`DISPLAY-HINT "1x:"`) | 6 octets | `00:1b:21:3c:4d:5e` |
| `DisplayString` (`"255a"`) | octets | `GigabitEthernet0/0/0` |
| `IpAddress` | 4 octets | `198.51.100.252` |
| `DateAndTime` | 8 or 11 octets | RFC 3339 timestamp |
| With `UNITS "milliseconds"` | `200` | `200 milliseconds` |

Octet strings with no `DISPLAY-HINT` go through `mib.FormatOctets`:

1. Trailing NUL octets are dropped.
2. The rest is text when every octet is printable ASCII, tab, newline or carriage return.
3. Otherwise all the original octets render as colon-separated hex.

| Raw value | Rendered |
|---|---|
| `eth0\x00\x00` | `eth0` |
| `ab\x00cd` | `61:62:00:63:64` |
| `\x04\x00` | `04:00` |
| `\x00\x00` | `00:00` |

A non-empty value never renders as empty.

## API features with no verb

| Feature | Endpoint | In the Go client |
|---|---|---|
| Enable or disable a device | `PUT /api/devices/{id}` | yes, `SetEnabled` |
| Fleet status with states and summary | `GET /api/devices/status` | no |
| Status of one device by name | `GET /api/devices/status/{name}` | no |
| One MIB by name | `GET /api/mibs/{name}` | no |
| Walk an address that is not configured | `POST /api/snmp/walk` | no |
| Alarms | `GET /api/alarms` | no |
| Generated dashboards | `POST /api/dashboards/generate`, `GET /api/devices/{id}/dashboard`, `GET /api/mibs/{id}/dashboard` | no |
| Range query with explicit start and end | `POST /api/metrics/query` | no |
| Metric stream | `GET /ws` | no |
