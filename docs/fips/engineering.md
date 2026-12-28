# FIPS 140-3

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-28
> Conflicts with this document are defects. Fix them here first.

go-netmon has an ordinary build and a FIPS build. The FIPS profile is
incomplete and tracked in
[#4](https://github.com/jeremyhahn/go-netmon/issues/4): SNMPv3 encryption fails
in it.

## The module

Built on the Go Cryptographic Module v1.26.0, NIST certificate 5581, run in its approved mode.

That sentence describes a FIPS build with `GODEBUG=fips140=only`. It is the only
claim that a page, a release note or a help text may make. The certificate
belongs to the module, not to go-netmon.

| Module | Used for |
|---|---|
| v1.26.0 | every FIPS build: `FIPS=1`, the `_fips` archives and the `-fips` images. The FIPS tests run with it |
| `latest`, the module source in the Go toolchain | every standard release archive and image. The FIPS tests run with it a second time, to see a change in the coming module early. No FIPS artifact is built with it |

A standard release binary starts with `fips140=on`: approved algorithms run
through the module, and the others still work. It is not a FIPS artifact, and
nothing is claimed for it. A local `make build-all` without `FIPS=1` sets no
module.

`FIPS_MODULE` in the `Makefile` is the version. `FIPS_MODULE_RECORDED` is the name
that `go version -m` prints for it, which includes the hash of the module's
source: `GOFIPS140=v1.26.0-cd900eea`. A standard release binary records
`GOFIPS140=latest`. To move to another version, change both variables, the
`fips` jobs of `ci.yml` and `release.yml`, and this page.

`make release-check-modules` reads every binary in the release archives and fails
if one records another module or none. The image builds check their binaries in
the same way with `make check-build-module`.

## Build and run

| | Ordinary | FIPS |
|---|---|---|
| Build | `make build-all` | `make build-all FIPS=1` |
| One binary with Go | `go build ./cmd/webui` | `GOFIPS140=v1.26.0 go build -tags fips ./cmd/webui` |
| Local images | `make docker-build docker-build-webui` | `make docker-build docker-build-webui FIPS=1` |
| Release archives | `make release-build` | `make release-build-fips` |
| Run | no setting | `GODEBUG=fips140=only` in the environment |
| Release archive name | default | `_fips` suffix |
| Published image tag | default | `-fips` suffix; `NETMON_VARIANT=-fips` with `docker-compose.prod.yml` |

`FIPS=1` sets `GOFIPS140=v1.26.0` and `-tags fips` for the `build*`,
`release-build` and `docker-build*` targets. The `test*` targets do not add the
tag. A local FIPS image has the same name as the ordinary one,
`go-netmon:latest` or `go-netmon-webui:latest`.

**Set `GODEBUG=fips140=only` yourself.** The images, the systemd units and the
compose files do not set it. Without it, a FIPS binary runs with
`fips140=on`.

Use `only`, not `on`. With `on`, Go still permits algorithms that are not
approved. With `only`, such an operation returns an error or panics.

The refusals of SNMPv1, v2c, MD5, SHA-1 and DES, and the 501 answer of `/ws`,
come from the `fips` tag. They apply with each `GODEBUG` value.

## What works

The table states the behaviour with `GODEBUG=fips140=only`.

| Feature | FIPS build |
|---|---|
| SNMPv3 `noAuthNoPriv` | works |
| SNMPv3 `authNoPriv` with SHA224, SHA256, SHA384 or SHA512 | works |
| SNMPv3 `authPriv` | accepted by the configuration, **fails at the first encrypted request** |
| SNMPv3 `MD5`, `SHA` (SHA-1) and `DES` | refused when the device is configured |
| SNMPv1 and v2c | refused when the device is configured: they have no cryptographic protection |
| Web UI and REST API | work |
| Live metric stream, `GET /ws` | answers 501 with the reason |

SNMPv3 encryption fails because every AES privacy protocol (`AES` or its other
name `AES128`, `AES192`, `AES256`, `AES192C` and `AES256C`) uses CFB mode, which
Go refuses under `fips140=only`. The failure comes after the device answers the
SNMPv3 engine discovery. A web UI test or walk then answers 502, and the error
contains `use of CFB is not allowed in FIPS 140-only mode`. With `fips140=on`,
encryption works, but Go does not enforce approved algorithms.

The poller and the web UI refuse a device in one of these ways. The reason names
the setting and its value.

| Where the device comes from | Result |
|---|---|
| Configuration file, read by the poller | the poller does not start; the error names the device |
| Configuration file, read by the web UI | the web UI logs a warning and starts with the defaults; it uses nothing from the file |
| Configuration file, reloaded by the web UI on `SIGHUP` | the reload is refused; the running alarm rules stay |
| Synchronization from the web UI | the device is skipped and the reason is logged; the others are polled |
| Control API, register or update | 400 with the reason; a device already held stays as it was |
| Web UI, create or update | 400 with the reason; nothing is stored |
| Web UI, import or its dry run | the import is rejected; the answer lists every refused device |
| Web UI, test or walk | 400 with the reason; nothing is sent to the device |

A test request without `snmp_version` means v2c, so a FIPS build refuses it. A
walk request without `snmp_version` is refused by both builds.

An import checks only the SNMP version, because the document carries no SNMPv3
settings. A stored device that the import updates keeps its SNMPv3 settings. If
they are refused ones, the import succeeds and the device stays refused.

A refused device that an ordinary build stored in the web UI stays listed and
can be deleted. It is not polled, tested or walked. An update through the device
form or API is accepted only if it gives the device permitted settings.

`config.example.yaml` has an SNMPv2c device and an SNMPv3 device with SHA-1, so
a FIPS build refuses it as shipped. Change those devices first.

An ordinary build accepts MD5, SHA-1 and DES, because old devices offer nothing
else.

The live stream is absent because the WebSocket handshake (RFC 6455) requires SHA-1. Poll
the REST API instead.

### Add a device to a FIPS build

The device form of the web UI offers only `SHA` and `MD5` for authentication, and
`AES` and `DES` for encryption, in both builds. A FIPS build refuses `SHA`, `MD5`
and `DES`, so add an `authNoPriv` device with the CLI or the API:

```sh
export NETMON_AUTH_PASSWORD='<passphrase>'
netmon device add --name router-1 --address 198.51.100.10 \
    --version 3 --username monitor --auth-protocol SHA256
```

The form keeps the stored protocol when you edit such a device.

## How it is built

- The `fips` tag removes the code that selects a refused algorithm.
  `internal/snmp/v3_legacy.go` registers MD5, SHA-1 and DES and has the
  constraint `!fips`. `internal/snmp/v3.go` registers the SHA-2 and AES protocols
  of both builds.
- `internal/snmppolicy` lists what the build refuses and why. `Device.Validate`,
  the control API, and the web UI's device update, device store, import and SNMP
  probe call `snmppolicy.Check`, which returns a `*snmppolicy.RefusedError`. The
  list is empty in an ordinary build.
- `internal/webui/api/websocket_fips.go` supplies the 501 answer.
- `GODEBUG=fips140=only` makes the runtime refuse an operation that is not
  approved, also in the standard library and in dependencies.

The binary still links packages such as `crypto/md5`, because its dependencies
import them. The guarantee is that go-netmon does not select them and that the
runtime refuses them. Both parts are necessary.

## CI

The `fips` job in `.github/workflows/ci.yml` builds and tests with the `fips`
tag and `GODEBUG=fips140=only`, once with `GOFIPS140=v1.26.0` and once with
`GOFIPS140=latest`. `CI Passed` needs both. The job runs on a push to `main`,
on `workflow_dispatch`, and on a pull request with the label `ci:full`. The
release workflow has its own required FIPS job, with the same settings. Neither
job runs the integration tests; those use the ordinary build.

Do not change the job to `fips140=on` to make it pass. Correct the call site, or
put the feature behind the tag.

## Adding a feature that needs cryptography

1. Use an approved algorithm if the protocol permits it.
2. If not, put the feature and its tests behind `//go:build !fips`, give the
   FIPS build a clear error, and add a row to the table above. A refused device
   setting is an entry in `internal/snmppolicy/policy_fips.go`. A test that
   needs any device takes it from `testsupport.PollableAccess`.
3. Keep the feature in the ordinary build.
4. Build and test both configurations:

```sh
go build ./...
go test -count=1 ./...
GOFIPS140=v1.26.0 go build -tags fips ./...
GOFIPS140=v1.26.0 GODEBUG=fips140=only go test -count=1 -tags fips ./...
GOFIPS140=latest GODEBUG=fips140=only go test -count=1 -tags fips ./...
```
