# go-netmon

[![CI](https://github.com/jeremyhahn/go-netmon/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/jeremyhahn/go-netmon/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/jeremyhahn/go-netmon?include_prereleases&sort=semver)](https://github.com/jeremyhahn/go-netmon/releases)
[![License](https://img.shields.io/github/license/jeremyhahn/go-netmon)](LICENSE)
[![Go Reference](https://pkg.go.dev/badge/github.com/jeremyhahn/go-netmon.svg)](https://pkg.go.dev/github.com/jeremyhahn/go-netmon)

go-netmon is an SNMP network monitor written in Go. It polls routers, switches,
servers and PDUs for the objects their MIBs define, writes every sample to
Prometheus over remote-write, and serves a web UI, an HTTP API and a `netmon`
CLI for managing devices, MIBs and dashboards. Prometheus is its time-series
store; go-netmon keeps only its configuration and MIB catalog, in PebbleDB.

## Status

Pre-1.0. Configuration, the HTTP API and metric names can still change between
minor releases; read [CHANGELOG.md](CHANGELOG.md) before upgrading.

> **Security:** the API and web UI have no authentication, and some API routes
> return SNMP credentials. Run them on a trusted network only; see [SECURITY.md](SECURITY.md).

## Features

- SNMPv1, v2c and v3 polling, per-device intervals, parallel across devices
- MIB import from files, with on-demand parsing of the modules a device uses
- Prometheus remote-write export with bounded batches and export-health counters
- Web UI with live per-device dashboards, alarms and MIB management
- Grafana dashboard generation, one file per imported MIB module
- Entity sensor and optical DOM readings, scaled to real units
- Native systemd deployment, cold backup and restore, config export and import
- An optional FIPS 140-3 build

The status of each feature is in [docs/SPEC.md](docs/SPEC.md).

## Install

### Release archives

Download `go-netmon_<version>_linux_amd64.tar.gz` or
`go-netmon_<version>_linux_arm64.tar.gz` from
[GitHub Releases](https://github.com/jeremyhahn/go-netmon/releases). Each holds
the five binaries, an example configuration and the systemd units. Each has a
`_fips` variant (`go-netmon_<version>_linux_amd64_fips.tar.gz`) built for FIPS
140-3 mode; see [docs/fips/engineering.md](docs/fips/engineering.md). To fetch the latest release and
verify it before extracting it:

```sh
tag=$(curl -fsSLo /dev/null -w '%{url_effective}' https://github.com/jeremyhahn/go-netmon/releases/latest)
tag=${tag##*/}
base=https://github.com/jeremyhahn/go-netmon/releases/download/${tag}
curl -LO "${base}/go-netmon_${tag#v}_linux_amd64.tar.gz"
curl -LO "${base}/SHA256SUMS"
sha256sum --ignore-missing -c SHA256SUMS
gh attestation verify "go-netmon_${tag#v}_linux_amd64.tar.gz" --repo jeremyhahn/go-netmon
```

A release also carries a CycloneDX SBOM, `go-netmon_<version>_sbom.cdx.json`.

### Container images

Multi-arch (amd64, arm64) images are published to GitHub Container Registry:

| Image | Contents |
|---|---|
| `ghcr.io/jeremyhahn/go-netmon` | the poller |
| `ghcr.io/jeremyhahn/go-netmon-webui` | the web UI |

Tags are `X.Y.Z`, `X.Y` and `latest`; the FIPS builds are tagged `X.Y.Z-fips`,
`X.Y-fips` and `latest-fips`. `latest` follows the latest release: before 1.0
that is every release, `-alpha` included.

```sh
docker pull ghcr.io/jeremyhahn/go-netmon:latest
docker pull ghcr.io/jeremyhahn/go-netmon-webui:latest
```

### go install

Requires the Go version in [go.mod](go.mod).

```sh
go install github.com/jeremyhahn/go-netmon/cmd/...@latest
```

This installs the five binaries and `check-oid`, a tool that looks an OID up in a
MIB store.

### From source

```sh
git clone https://github.com/jeremyhahn/go-netmon.git
cd go-netmon
make build-all   # all five binaries into ./bin
```

## Quick start

The Docker Compose stack runs the poller, the web UI, Prometheus and Grafana. It
needs Docker with the Compose plugin.

1. Create the configuration, and set the API port the stack publishes:

   ```sh
   cp config.example.yaml config.yaml
   ```

   In `config.yaml`, change `api.listen_address` from `":8080"` to `":9080"`, and
   replace the sample devices with your own.

2. Build and start the stack:

   ```sh
   make run
   ```

3. Open the web UI at <http://localhost:8082>. Add devices in the Devices tab,
   import MIBs and assign them to devices.

| Service | Address |
|---|---|
| Web UI | <http://localhost:8082> |
| Prometheus | <http://localhost:9091> |
| Grafana | <http://localhost:3000>, user `admin`, password `admin` |
| Poller API | <http://localhost:9080> |
| Poller metrics | <http://localhost:9100/metrics> |

`make status`, `make logs` and `make stop` manage the stack. `make run` first
stops a stack that is already running and removes its network. It touches no other
Docker network.

To run the poller without Docker, point `prometheus.remote_write_url` in
`config.yaml` at a Prometheus started with `--web.enable-remote-write-receiver`,
then:

```sh
CONFIG_PATH=./config.yaml go-netmon -api-listen 127.0.0.1:9080 -metrics-listen 127.0.0.1:9100
```

For a permanent installation as systemd services, see
[docs/deployment/user.md](docs/deployment/user.md).

## Configuration

The poller and the web UI read one YAML file. `CONFIG_PATH` names it.
[config.example.yaml](config.example.yaml) shows the common settings. A listen
address or service URL is taken from the first of these that sets it:

1. the command-line flag;
2. the environment variable;
3. the file;
4. the default.

| Setting | Flag | Environment variable | Default |
|---|---|---|---|
| Poller API address | `go-netmon -api-listen` | `NETMON_API_LISTEN_ADDRESS` | `0.0.0.0:8080` |
| Poller metrics address | `go-netmon -metrics-listen` | `NETMON_METRICS_LISTEN_ADDRESS` | `0.0.0.0:9100` |
| Web UI address | `webui -listen` | `NETMON_WEBUI_LISTEN_ADDRESS` | `:8080` |
| Prometheus the web UI queries | `webui -prometheus` | `NETMON_WEBUI_PROMETHEUS_URL` | `http://localhost:9091` |
| Poller the web UI manages | `webui -poller` | `NETMON_WEBUI_POLLER_URL` | `http://localhost:9080` |

## Binaries

| Binary | Source | Purpose |
|---|---|---|
| `go-netmon` | [cmd/go-netmon](cmd/go-netmon) | SNMP poller, control API and Prometheus exporter |
| `webui` | [cmd/webui](cmd/webui) | web UI and management API |
| `netmon` | [cmd/netmon](cmd/netmon) | command-line client of the management API ([docs/cli/cli.md](docs/cli/cli.md)) |
| `netmon-backup` | [cmd/netmon-backup](cmd/netmon-backup) | backs up, verifies and restores a deployment ([docs/backup-restore/](docs/backup-restore/user.md)) |
| `mib-importer` | [cmd/mib-importer](cmd/mib-importer) | downloads Cisco MIB files and generates dashboards ([docs/mibs/cli.md](docs/mibs/cli.md)) |

`netmon version` prints the version a build was made from. A binary installed with
`go install` prints `dev`.

## Documentation

- [docs/README.md](docs/README.md): index of all documentation
- [docs/SPEC.md](docs/SPEC.md): features and their status
- [docs/deployment/user.md](docs/deployment/user.md): install and upgrade as services
- [docs/config-export-import/user.md](docs/config-export-import/user.md): move a configuration between instances
- [docs/web-ui/user.md](docs/web-ui/user.md): use the web UI
- [docs/api/api.md](docs/api/api.md): the HTTP API
- [docs/deployment/architecture.md](docs/deployment/architecture.md#6-security-posture): what is and is not defended
- [ROADMAP.md](ROADMAP.md): planned work

## Development

```sh
make install-tools      # golangci-lint, at the version the checks use, and govulncheck
make build-all          # all five binaries into ./bin
make test               # unit tests with the race detector; no Docker needed
make integration-test   # integration suite; needs Docker with the Compose plugin
make ci-fast            # formatting, vet, lint, unit tests, build and MIB validation; no Docker needed
make ci                 # ci-fast, then integration-test; needs Docker
```

[CONTRIBUTING.md](CONTRIBUTING.md) has the full list and how to send a change.
Report security issues privately as described in [SECURITY.md](SECURITY.md).

## License

Apache License 2.0. See [LICENSE](LICENSE).
