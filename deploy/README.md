# Deploying go-netmon

`scripts/deploy.sh --host <host>` builds the binaries, stages them with the MIBs, the
configuration, the alert rules and the unit files, ships the lot over SSH and
runs `install.sh` on the far side. `make deploy HOST=<host>` runs it with
`--with-prometheus`. With `--no-start` it installs and enables the units and
starts nothing. Services that already run keep the old binaries until they are
restarted.

To install from a published release instead of a checkout, see
[docs/deployment/user.md](../docs/deployment/user.md#8-installing-a-release):
each release archive carries the go-netmon binaries and the unit files in
`deploy/`.

## What the payload contains

| | |
|---|---|
| `bin/` | the binaries, built `CGO_ENABLED=0` so they do not care what libc the host has; `prometheus` with `--with-prometheus` |
| `mibs/standard` | the IETF base set, so a fresh install can parse the standard modules; replaced on every deploy |
| `config.yaml` | seeded on first install only; an existing one is left alone unless `--force-config` |
| `prometheus.yml` | installed with `--with-prometheus` only; seeded like `config.yaml` |
| `rules/` | installed with `--with-prometheus` only; the shipped rule files are overwritten, other files in `/etc/go-netmon/rules` stay |
| `*.service` | the unit files |

The web page is **not** in the payload. It is inside the binary.

`go-netmon.service` and `go-netmon-webui.service` set `LimitMEMLOCK=16M`. The
poller opens the sealed SNMP credentials into locked memory. The Compose files
set the same through `ulimits: memlock`. How it is sized, and what too small looks like:
[docs/deployment/user.md](../docs/deployment/user.md#locked-memory).

## After a deploy

The web UI loads every imported MIB module before it binds, which can take
minutes. Until then `systemctl is-active` says `activating`. The poller keeps
running with the device list it already has.

A dashboard with `catalog_unavailable` set means that the web UI could not read
the metric catalog from Prometheus. To wait for a dashboard rather than for the port:

```
until out=$(curl -fsS --max-time 20 http://127.0.0.1:8080/api/devices/1/dashboard) \
  && ! grep -q catalog_unavailable <<<"$out"; do sleep 10; done
```

## Reloading without a restart

```
systemctl reload go-netmon-webui
```

Re-reads `/etc/go-netmon/config.yaml` and applies the `alarms:` section. Nothing
else in the file is re-applied — everything else is bound at startup — and a
file that will not parse or will not validate leaves the running rules exactly
as they were, with the reason in the journal. See
[docs/alarms/user.md](../docs/alarms/user.md).

## Checking that samples are actually arriving

```
curl -s localhost:9100/metrics | grep gonetmon_export
```

`gonetmon_export_dropped_samples_total{reason=...}` is the one to read first:
non-zero means samples were collected from a device and never delivered, and the
reason says which fault it is. One or two against `superseded` after a device
edit are normal.

[docs/metrics/user.md](../docs/metrics/user.md#is-anything-lost) has the table of
reasons, and what a device edit should and should not move.
