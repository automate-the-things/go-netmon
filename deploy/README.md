# Deploying go-netmon

> **Status: REFERENCE** · Last verified: 2026-12-23
> What `scripts/deploy.sh` installs on a host, and how to check the result.

`scripts/deploy.sh` builds the binaries, copies them to the host over SSH with
the files below, and runs `install.sh` there. `make deploy` calls the same
script:

```sh
scripts/deploy.sh --host monitor.example.com --user ops
make deploy HOST=monitor.example.com USER=ops
```

- All options: [docs/deployment/cli.md](../docs/deployment/cli.md)
- First install, upgrades and troubleshooting:
  [docs/deployment/user.md](../docs/deployment/user.md)
- Install from a published release instead of a checkout:
  [Installing a release](../docs/deployment/user.md#8-installing-a-release)

## What is installed

| Payload | Contents |
|---|---|
| `bin/` | `go-netmon`, `go-netmon-webui`, `netmon`, `netmon-backup` and `mib-importer`, static linux/amd64 builds |
| `mibs/standard` | the standard modules, so a new install can parse them |
| `config.yaml` | installed only when the host has none |
| `*.service` | the systemd units |
| `prometheus.yml` | only with `--with-prometheus`; installed only when the host has none |
| `rules/` | only with `--with-prometheus`; each deploy replaces the shipped rule files |

`--force-config` replaces an existing `config.yaml` and `prometheus.yml`. The
old file is kept beside the new one as `<file>.replaced-<timestamp>`.

The web page is built into the `go-netmon-webui` binary, so it is not a separate
file.

Both go-netmon units set `LimitMEMLOCK=16M`, and the Compose files set the same
limit with `ulimits: memlock`. See
[Locked memory](../docs/deployment/user.md#locked-memory).

## After a deploy

The web UI reads its MIB catalog before it serves. The first start can take
minutes, and `systemctl is-active go-netmon-webui` says `activating` until it is
done. See
[Restarting the web UI](../docs/deployment/user.md#restarting-the-web-ui).

A dashboard with `catalog_unavailable` set means the web UI could not read the
metric catalog. To wait for a dashboard rather than for the port:

```sh
until out=$(curl -fsS --max-time 20 http://127.0.0.1:8080/api/devices/1/dashboard) \
  && ! grep -q catalog_unavailable <<<"$out"; do sleep 10; done
```

To apply a change to the `alarms:` section without a restart, run
`systemctl reload go-netmon-webui`. See
[docs/alarms/user.md](../docs/alarms/user.md).

## Checking that samples arrive

```sh
curl -s localhost:9100/metrics | grep gonetmon_export
```

Read `gonetmon_export_dropped_samples_total` first. A value above zero means
samples were collected and not delivered, and the `reason` label says why.
[docs/metrics/user.md](../docs/metrics/user.md) explains each reason.
