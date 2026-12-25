# Deployment — user guide

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-24
> Conflicts with this document are defects. Fix them here first.

How to put go-netmon on a machine and keep it there. `HOST` is the appliance
and `USER` is an SSH account on it that can `sudo` without a password.

## 1. What the appliance needs

- Linux on x86-64, with systemd.
- SSH access, and `sudo` that does not prompt.
- 4 GB of RAM and 4 cores. The units' limits are sized for that.
- Disk for 90 days of metric history. As a guide, 35,000 active series need
  about 180 MB per day, or 16 GB for 90 days.
- Locked memory (`RLIMIT_MEMLOCK`) for the SNMP credentials; the units ask for
  it themselves, see [Locked memory](#locked-memory).
- Nothing else. No Docker, no Go toolchain, no checkout of this repository.

### Locked memory

The poller keeps every device's SNMP community string and SNMPv3 passphrases
sealed, and opens them into locked memory only for the length of one request.
The web UI holds them in clear text. One open locks at most 24 KiB, and the
poller keeps 12 KiB locked for as long as it runs. The poller sizes a budget
from `RLIMIT_MEMLOCK` when it seals the first credential, and logs it once
(`credential locked-memory budget`). While the budget is in use, an open waits
instead of failing.

| Where | Setting | Holds at once |
|---|---|---|
| systemd units in `deploy/` | `LimitMEMLOCK=16M` | about 680 opens |
| Docker Compose files | `ulimits: memlock` of 16777216 | the same |
| Docker default, or systemd before 253 | 64 KiB | two; every other poll waits |

When the limit is too small to open a device's credentials, the poller does not
poll that device and logs `RLIMIT_MEMLOCK is N bytes, below the M bytes opening
a credential needs`. If the device is in the poller's own `config.yaml`, the
poller does not start. Raise it: `LimitMEMLOCK=` in the unit, `ulimits: memlock` in Compose,
`docker run --ulimit memlock=<bytes>`, or `ulimit -l`. To size it
for a fleet that polls all at once, allow 24 KiB per device plus 12 KiB in all,
and round up.

The machine that runs `make deploy` needs a Go toolchain and, for
`make prometheus-bin`, Docker.

## 2. First deployment

```sh
make prometheus-bin                      # once, stages dist/prometheus
make deploy HOST=monitor.example.com USER=ops
```

That builds five static binaries, ships them with the bundled standard MIBs,
the alert rules and the unit files, creates the `go-netmon` and `prometheus` system accounts,
writes `/etc/go-netmon/`, and enables and starts three services. It prints each
step and exits non-zero if any unit fails to come up, with that unit's last 30
journal lines.

Then open `http://HOST:8080` and add devices. **Read
[security posture](architecture.md#6-security-posture) first**:
the web UI is unauthenticated and returns SNMP community strings and SNMPv3
passwords to anyone who reaches it.

To see what would happen without doing it:

```sh
make deploy-dry-run HOST=monitor.example.com USER=ops
```

## 3. Redeploying

Use the same command. New binaries, bundled standard MIBs and alert rules replace
the old ones, unit files are rewritten only if they changed, and your
configuration and data are left alone. A deploy with Prometheus overwrites the
shipped rule files in `/etc/go-netmon/rules`. Other files in the directory stay.

```sh
make deploy HOST=monitor.example.com USER=ops
```

To replace the configuration too:

```sh
make deploy HOST=monitor.example.com USER=ops DEPLOY_ARGS=--force-config
```

Each replaced file is kept beside the new one as `<file>.replaced-<timestamp>`.

## 4. Migrating an existing deployment

Moving a containerised go-netmon onto an appliance is two steps: take a backup
on the old host, restore it on the new one.

**On the old host**, with the stack running:

```sh
make backup BACKUP_ARGS='--name premigration'
```

That stops the stack for the length of the copy, because Pebble and the
Prometheus TSDB cannot be copied safely while they are written. It starts the
stack again when the copy ends, fails or is interrupted. If stopping the services
fails or is interrupted, start them by hand.

**Then, from anywhere that can reach both:**

```sh
make deploy  HOST=monitor.example.com USER=ops             # appliance first
make migrate HOST=monitor.example.com USER=ops FROM=backups/premigration \
    MIGRATE_ARGS=--replace
```

`--replace` is needed because the deploy has already started the services,
which create their own data. Without it `migrate.sh` refuses.

What moves, and what it means if you skip it:

| Component | Lands in | If you lose it |
|---|---|---|
| `metrics` | `/var/lib/prometheus` | **All monitoring history.** go-netmon stores no samples itself. |
| `webui` | `/var/lib/go-netmon/webui` | **Every device added through the web UI.** They live here, not in `config.yaml`. |
| `poller` | `/var/lib/go-netmon/poller` | Uploaded MIB modules. You can import them again. |
| `grafana` | not restored | Nothing. Dashboards regenerate from MIBs. |
| `config.yaml`, `prometheus.yml`, the MIB tree | not moved | Copy your settings and your own MIB files by hand. |

The migration verifies checksums before it stops anything, restores each
component into `<dir>.incoming` and renames it into place, and keeps whatever
was there before as `<dir>.replaced`. The source host is never contacted.
Decommission the old stack yourself, after section 5 passes.

If the backup is already sitting on the appliance:

```sh
./scripts/migrate.sh --host monitor.example.com --user ops \
    --remote-backup --backup /var/backups/premigration --replace
```

## 5. Confirming a deployment

Run these on the appliance:

```sh
systemctl is-active go-netmon go-netmon-webui prometheus

# Prometheus replays its write-ahead log first, which can take minutes on a
# migrated TSDB. Wait for ready, not healthy.
curl -s http://127.0.0.1:9090/-/ready

# Same devices as before?
curl -s http://127.0.0.1:8080/api/devices | jq '.devices | length'

# Same history? minTime is the oldest sample in the head block, in ms.
curl -s http://127.0.0.1:9090/api/v1/status/tsdb | jq '.data.headStats'
```

To check that samples reach Prometheus, read the poller's export counters:

```sh
curl -s http://127.0.0.1:9100/metrics | grep gonetmon_export
```

Read `gonetmon_export_dropped_samples_total` first. A value above zero means that
samples were collected and not delivered. The `reason` label says why; see
[Reading the export counters](../metrics/user.md#is-anything-lost).

After a migration, compare the device count with the old deployment, and open a
chart that spans the time before the migration. Then clean up. The uploaded
backup holds SNMP credentials:

```sh
sudo sh -c 'rm -rf /var/lib/go-netmon/*.replaced /var/lib/prometheus.replaced'
rm -rf /tmp/go-netmon-migrate.*
```

## 6. Day-to-day

```sh
systemctl status go-netmon
journalctl -u go-netmon -f           # JSON lines
journalctl -u go-netmon -p err       # errors only
systemctl restart go-netmon
```

To change the logging level, edit `logging.level` in
`/etc/go-netmon/config.yaml` and restart.

### Restarting the web UI

Every restart of `go-netmon-webui` takes the dashboard down until its MIB
catalog is loaded. The catalog is kept in `/var/lib/go-netmon/webui/mib.db`, and
a restart parses only modules whose files changed. The first start, or a start
after that store was moved or emptied, parses everything and can take minutes.
The unit allows 900 seconds.

A slow start and a stuck one look the same on the port. To tell them apart:

- `systemctl is-active go-netmon-webui` says `activating` until the web UI
  serves. Do not restart a unit that is `activating`.
- `systemctl status go-netmon-webui` shows a counter, such as
  `loading imported MIB modules: 84/176 (CISCO-PROCESS-MIB)`. It moves while the
  load makes progress.
- The journal logs `the web UI is ready to serve` and how long the start took.

To wait for it:

```sh
until curl -fsS -o /dev/null http://127.0.0.1:8080/; do sleep 5; done
```

A dashboard with `catalog_unavailable` set means that the web UI could not read
the metric catalog from Prometheus. To wait for the dashboard of device 1, not
only for the port:

```sh
until out=$(curl -fsS --max-time 20 http://127.0.0.1:8080/api/devices/1/dashboard) \
  && ! grep -q catalog_unavailable <<<"$out"; do sleep 10; done
```

`systemctl reload go-netmon-webui` re-reads the configuration and applies the
alarm rules without a restart. Every other setting needs a restart. A file that
does not load leaves the running rules in place and logs the reason.

On boot, the poller waits for the web UI to serve before it starts.

## 7. When something is wrong

**The poller exits immediately.** Look for
`prometheus.remote_write_url cannot be empty`. The poller has no local sample
storage and refuses to run without somewhere to write. Either deploy the local
Prometheus or point the URL at one that exists.

**The poller runs but no device metrics appear.** The device list comes from
the web UI. If `go-netmon-webui` is down, the poller starts with nothing to
poll and logs `Continuing with local configuration...`. Check
`journalctl -u go-netmon-webui`, then restart the poller once the web UI is up.
A good start logs `Successfully synchronized N devices from WebUI`. The line
`0 enabled devices` is normal: it counts the devices in `config.yaml` only.

**Prometheus will not become ready after a migration.** WAL replay over a large
restored TSDB takes minutes. `journalctl -u prometheus` reports replay
progress. If it is being killed instead, look for `MemoryMax` in the log and
raise the ceiling in the unit.

**A unit dies on a permission error for a path you just added.** The units run
under `ProtectSystem=strict`; anything writable has to be named in
`ReadWritePaths`.

**Metric history older than 90 days disappears.** That is
`--storage.tsdb.retention.time=90d` in `prometheus.service`. Raise it before you
need the data; expired blocks are gone.

## 8. Installing a release

Every release on
[GitHub Releases](https://github.com/jeremyhahn/go-netmon/releases) carries,
for `<ver>` the version without its `v` (`0.2.0`):

| Asset | Contents |
|---|---|
| `go-netmon_<ver>_linux_amd64.tar.gz`, `..._linux_arm64.tar.gz` | `go-netmon`, `webui`, `netmon`, `netmon-backup`, `mib-importer` (static, `CGO_ENABLED=0`), `LICENSE`, `README.md`, `config.example.yaml`, `deploy/*.service` |
| `go-netmon_<ver>_linux_<arch>_fips.tar.gz` | the same, built with the Go Cryptographic Module (`GOFIPS140=latest`, `-tags fips`); see [docs/fips/engineering.md](../fips/engineering.md) |
| `go-netmon_<ver>_sbom.cdx.json` | CycloneDX SBOM of the module's dependencies |
| `SHA256SUMS` | the checksum of every asset above |

Before 1.0 every release, `-alpha` and `-rc.N` included, is the Latest
release. From 1.0 on, `-alpha` and `-rc.N` releases are marked as
pre-releases.

### Download and verify

The latest release (or set `ver` to the one you want, without its `v`):

```sh
tag=$(curl -fsSLo /dev/null -w '%{url_effective}' https://github.com/jeremyhahn/go-netmon/releases/latest)
ver=${tag##*/v}
base=https://github.com/jeremyhahn/go-netmon/releases/download/v$ver
curl -LO "$base/go-netmon_${ver}_linux_amd64.tar.gz"
curl -LO "$base/SHA256SUMS"
sha256sum -c --ignore-missing SHA256SUMS

# Build provenance and the SBOM attestation, signed by the release workflow.
gh attestation verify "go-netmon_${ver}_linux_amd64.tar.gz" --repo jeremyhahn/go-netmon
gh attestation verify "go-netmon_${ver}_linux_amd64.tar.gz" --repo jeremyhahn/go-netmon \
  --predicate-type https://cyclonedx.org/bom

tar -xzf "go-netmon_${ver}_linux_amd64.tar.gz"
```

The unit files in `deploy/` expect the binaries in `/usr/local/bin`, with the
web UI installed as `go-netmon-webui`:

```sh
cd "go-netmon_${ver}_linux_amd64"
sudo install -m 0755 go-netmon netmon netmon-backup mib-importer /usr/local/bin/
sudo install -m 0755 webui /usr/local/bin/go-netmon-webui
```

The accounts, directories, configuration and Prometheus that the units also
need are what `make deploy` (section 2) sets up; on a host prepared that way,
installing the binaries and restarting the units is an upgrade.

### Container images

Multi-arch (linux/amd64, linux/arm64) images on GHCR, each with build
provenance attested:

```sh
docker pull ghcr.io/jeremyhahn/go-netmon:latest
docker pull ghcr.io/jeremyhahn/go-netmon-webui:latest
gh attestation verify oci://ghcr.io/jeremyhahn/go-netmon:latest --repo jeremyhahn/go-netmon
```

| Tag | Moves |
|---|---|
| `X.Y.Z` | never; one per release, pre-releases included |
| `X.Y` | to each latest release of that minor |
| `latest` | to each latest release: before 1.0 every release, `-alpha` and `-rc.N` included; from 1.0 on only a plain `X.Y.Z` |

The FIPS builds carry the same tags with a `-fips` suffix: `0.2.0-fips`,
`0.2-fips`, `latest-fips`. `docker-compose.prod.yml` runs the poller image:
`NETMON_VERSION=0.2.0 docker compose -f docker-compose.prod.yml up -d`, with
`NETMON_VARIANT=-fips` for the FIPS build.
