# Deployment — user guide

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-28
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

The machine that runs `make deploy` needs a Go toolchain and, for
`make prometheus-bin`, Docker.

### Locked memory

The poller keeps every device's SNMP community string and v3 passphrases
sealed, and opens them into locked memory only for the length of one request.
The web UI does not seal credentials. One open locks at most 24 KiB: three
secrets, each a 4 KiB plaintext page and its data key's page. The poller also
keeps 12 KiB of keys locked while it runs. When it seals the first credential,
it sizes a budget from its `RLIMIT_MEMLOCK` and logs it once
(`credential locked-memory budget`). An open waits while the budget is in use;
it does not fail.

| Where | Setting | Holds at once |
|---|---|---|
| systemd units in `deploy/` | `LimitMEMLOCK=16M` | about 680 opens |
| Docker Compose files | `ulimits: memlock` of 16777216 | the same |
| Docker default, or systemd before 253 | 64 KiB | two; every other poll waits |

With a limit too small for a device's credentials, the poller does not poll that
device and logs `RLIMIT_MEMLOCK is N bytes, below the M bytes opening a
credential needs`. If the device is in the poller's own `config.yaml`, the poller
does not start. Raise the limit: `LimitMEMLOCK=` in the unit, `ulimits: memlock` in Compose,
`docker run --ulimit memlock=<bytes>`, or `ulimit -l`. To size it
for a fleet that polls all at once, allow 24 KiB per device plus 12 KiB in all,
and round up.

## 2. First deployment

```sh
make prometheus-bin                      # once, stages dist/prometheus
make deploy HOST=monitor.example.com USER=ops
```

That builds five static binaries, ships them with the bundled standard MIBs,
the alert rules and the unit files, creates the `go-netmon` and `prometheus`
system accounts, writes `/etc/go-netmon/`, and enables and starts three services. It prints each
step and exits non-zero if any unit fails to come up, with that unit's last 30
journal lines.

Then open `http://HOST:8080` and add devices. **Read
[security posture](architecture.md#6-security-posture) first**:
the web UI is unauthenticated, and some of its routes return SNMP credentials in
clear text to anyone who reaches it.

To see what would happen without doing it:

```sh
make deploy-dry-run HOST=monitor.example.com USER=ops
```

## 3. Redeploying

Use the same command. New binaries, bundled standard MIBs and alert rules
replace the old ones, unit files are rewritten only if they changed, and your
configuration and data are left alone. The services restart.

A deploy with Prometheus overwrites the shipped rule files in
`/etc/go-netmon/rules`. Other files there stay, so put your own alert rules in a
`.yml` file with another name. Do not edit a shipped one.

```sh
make deploy HOST=monitor.example.com USER=ops
```

To replace the configuration too:

```sh
make deploy HOST=monitor.example.com USER=ops DEPLOY_ARGS=--force-config
```

Each replaced file is kept beside the new one as `<file>.replaced-<timestamp>`.

To install without starting or restarting anything:

```sh
make deploy HOST=monitor.example.com USER=ops DEPLOY_ARGS=--no-start
```

The units are installed and enabled. Services that already run keep the old
binaries until you restart them.

## 4. Migrating an existing deployment

Moving a containerised go-netmon onto an appliance is two steps: take a backup
on the old host, restore it on the new one.

**On the old host**, with the stack running:

```sh
make backup BACKUP_ARGS='--name premigration'
```

That stops the stack for the length of the copy, because Pebble and the
Prometheus TSDB cannot be copied safely while they are written. It starts the
stack again, also after an error. If services do not start again,
`netmon-backup` exits with status 1, so `make backup` fails. The error says that
the backup is complete and names the services that are down. Start them by hand;
you can use the backup.

**Then, from anywhere that can reach both:**

```sh
make deploy  HOST=monitor.example.com USER=ops             # appliance first
make migrate HOST=monitor.example.com USER=ops FROM=backups/premigration \
    MIGRATE_ARGS=--replace
```

`--replace` is needed because the deploy has already created data on the
appliance, also with `--no-start`. Without it `migrate.sh` refuses.

What moves, and what it means if you skip it:

| Component | Lands in | If you lose it |
|---|---|---|
| `metrics` | `/var/lib/prometheus` | **All monitoring history.** go-netmon stores no samples itself. |
| `webui` | `/var/lib/go-netmon/webui` | **Every device added through the web UI.** They live here, not in `config.yaml`. |
| `poller` | `/var/lib/go-netmon/poller` | Uploaded MIB modules. You can import them again. |
| `grafana` | not restored | Dashboards generated from MIBs can be generated again. Changes made in Grafana stay behind. |
| `config.yaml`, `prometheus.yml`, the MIB tree | not moved | Your settings and your own MIB files. Copy them by hand. |

The migration verifies checksums before it stops anything, restores each
component into `<dir>.incoming` and renames it into place, and keeps whatever
was there before as `<dir>.replaced`. A `<dir>.replaced` from an earlier
migration is deleted. The source host is never contacted.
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

# Are samples delivered?
curl -s http://127.0.0.1:9100/metrics | grep gonetmon_export
```

Read `gonetmon_export_dropped_samples_total` first. Above zero, samples were
collected and not delivered, and the `reason` label says why; see
[Is anything lost](../metrics/user.md#is-anything-lost).

After a migration, compare the device count with the old deployment, and open a chart that spans
the time before the migration. Then clean up. The uploaded backup holds SNMP
credentials:

```sh
sudo sh -c 'rm -rf /var/lib/go-netmon/*.replaced /var/lib/prometheus.replaced'
rm -rf /tmp/go-netmon-migrate.*
```

## 6. Day-to-day

```sh
systemctl status go-netmon
journalctl -u go-netmon -f
systemctl restart go-netmon
```

The journal gives every line of the services the same priority, so
`journalctl -p err` does not find their errors. Search the text instead, for
example `journalctl -u go-netmon -g 'error|failed|warn'`.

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

The port answers before every dashboard is complete. A dashboard with
`catalog_unavailable` set means that the web UI could not read the metric catalog
from Prometheus. To wait for the dashboard of device 1:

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
`prometheus.remote_write_url: cannot be empty`. The poller has no local sample
storage and refuses to run without somewhere to write. Either deploy the local
Prometheus or point the URL at one that exists.

**The poller runs but no device metrics appear.** The device list comes from
the web UI. If `go-netmon-webui` is down, the poller starts with nothing to
poll and logs `Continuing with local configuration...`. A good start logs
`Successfully synchronized configuration` with the number of devices.
`Poller started successfully` with 0 in `enabled_devices` is normal: it counts the
devices in `config.yaml` only.
Check `journalctl -u go-netmon-webui`. When the web UI starts, it registers its
devices with the running poller. If it logs `failed to register device`, restart
the poller once the web UI is up.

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
| `go-netmon_<ver>_linux_<arch>_fips.tar.gz` | the FIPS build of the same (`GOFIPS140=v1.26.0`, `-tags fips`); see [docs/fips/engineering.md](../fips/engineering.md) |
| `go-netmon_<ver>_sbom.cdx.json` | CycloneDX SBOM of the module's dependencies |
| `SHA256SUMS` | the checksum of every asset above |

The FIPS build uses the Go Cryptographic Module v1.26.0. The FIPS tests also run
with the module of the Go toolchain (`latest`), but no FIPS archive or image is
built with it. Set `GODEBUG=fips140=only` to run the FIPS build.

The standard archives and images are built with `GOFIPS140=latest`. Their
binaries start with `fips140=on`: approved algorithms run through the module, and
the others, such as MD5 for an old SNMPv3 device, still work. They are not FIPS
builds.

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

### Upgrading Prometheus from version 2 to version 3

`docker-compose.prod.yml` runs Prometheus v3.14.0. In earlier releases it ran
v2.45.0. This section is for a stack of that file that already has a
`prometheus-data` volume. A new stack needs none of it.

**Back up before the new image opens the volume.** Prometheus 2.45 cannot read
a volume that version 3 has written, so a backup from before the upgrade is the
only way back to 2.45. A backup taken afterwards does not help. Do not run
`docker compose up` with the new file until step 2 has passed.

The commands run in the directory that holds `docker-compose.prod.yml`. They
name the Compose project `go-netmon`, the default of `netmon-backup`. Without
`-p`, Compose names a project after its directory: if yours has another name,
use it for `-p`, and add `--project <name>` to each `netmon-backup` command.
With the wrong name, Compose does not use your existing volume.
`<version>` is the go-netmon release the stack runs.

1. Back up. This stops the stack for the length of the copy and starts the same
   containers again, still on the old Prometheus. If `./mibs` is empty, use
   `--skip webui,poller,mibs`.

   ```sh
   export NETMON_VERSION=<version>
   netmon-backup backup --compose-file docker-compose.prod.yml --skip webui,poller --name pre-prometheus-3
   ```

2. Check the archive. Continue only if this succeeds.

   ```sh
   netmon-backup verify --compose-file docker-compose.prod.yml --from backups/pre-prometheus-3
   ```

3. Read the
   [Prometheus migration guide](https://prometheus.io/docs/prometheus/latest/migration/)
   if you changed `prometheus.yml` or the Prometheus flags, or have your own
   rules or dashboards. Version 3 removed some flags and PromQL functions, and
   it fails a scrape whose target sends no valid `Content-Type`, unless
   `fallback_scrape_protocol` is set.

4. Take the `docker-compose.prod.yml` of the new release, and set
   `NETMON_VERSION` to the release you want to run.

5. Optional: run v2.55 first. The guide suggests it as an intermediate version.
   Set the Prometheus image in the new file to a v2.55 release, do steps 6 and
   7, then set it back to `prom/prometheus:v3.14.0` and do them again. From
   version 3 you can then return to v2.55 and keep the data.

6. Start the stack:

   ```sh
   docker compose -p go-netmon -f docker-compose.prod.yml up -d
   ```

7. Confirm it. Prometheus can take minutes to become ready. The second command
   asks for a sample from two days ago; use a time at which the old stack was
   running. An empty `result` means that the history is not there.

   ```sh
   curl -s http://localhost:9090/-/ready
   curl -s --get http://localhost:9090/api/v1/query \
       --data-urlencode 'query=count(up)' \
       --data-urlencode "time=$(date -d '2 days ago' +%s)"
   ```

**To go back to 2.45**, set the image in `docker-compose.prod.yml` to
`prom/prometheus:v2.45.0`, but do not start the stack yourself. Restore the
metric history: the restore replaces the volume's contents and then starts the
stack on the image that the file names. Samples written since the backup are not
in the restored volume.

```sh
# Print the plan, change nothing (exits 1)
netmon-backup restore --compose-file docker-compose.prod.yml --from backups/pre-prometheus-3 --only metrics

# Apply it
netmon-backup restore --compose-file docker-compose.prod.yml --from backups/pre-prometheus-3 --only metrics --apply
```

The flags are in [backup-restore/cli.md](../backup-restore/cli.md), and the
backup of this file is described in
[backup-restore/user.md](../backup-restore/user.md#the-production-compose-file).
