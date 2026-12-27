# FIPS 140-3

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

go-netmon has an ordinary build and a FIPS build. The FIPS profile is
incomplete and tracked in
[#4](https://github.com/jeremyhahn/go-netmon/issues/4): SNMPv3 encryption fails
in it.

## Build and run

| | Ordinary | FIPS |
|---|---|---|
| Build | `make build-all` | `make build-all FIPS=1` |
| Same with Go | `go build ./...` | `GOFIPS140=latest go build -tags fips ./...` |
| Run | no setting | `GODEBUG=fips140=only` in the environment |
| Release archive | default | `_fips` suffix |
| Image tag | default | `-fips` suffix; `NETMON_VARIANT=-fips` with `docker-compose.prod.yml` |

**Set `GODEBUG=fips140=only` yourself.** The images, the systemd units and the
compose files do not set it.

Use `only`, not `on`. With `on`, Go still permits algorithms that are not
approved. With `only`, such an operation returns an error or panics.

## What works

The table states the behaviour with `GODEBUG=fips140=only`.

| Feature | FIPS build |
|---|---|
| SNMPv3 `noAuthNoPriv` | works |
| SNMPv3 `authNoPriv` with SHA224, SHA256, SHA384 or SHA512 | works |
| SNMPv3 `authPriv` | accepted by the configuration, **fails at the first request** |
| SNMPv3 `MD5`, `SHA` (SHA-1) and `DES` | refused when the device is configured |
| SNMPv1 and v2c | refused when the device is configured: they have no cryptographic protection |
| Web UI and REST API | work |
| Live metric stream, `GET /ws` | answers 501 with the reason |

SNMPv3 encryption fails because every AES privacy protocol (AES, AES192,
AES256, AES192C and AES256C) uses CFB mode, which Go refuses under
`fips140=only`.

The poller and the web UI refuse a device in one of these ways. The reason names
the setting and its value.

| Where the device comes from | Result |
|---|---|
| Configuration file | the poller does not start; the error names the device |
| Synchronization from the web UI | the device is skipped and the reason is logged; the others are polled |
| Control API, register or update | 400 with the reason; a device already held stays as it was |
| Web UI, create or update | 400 with the reason; nothing is stored |
| Web UI, import or its dry run | the import is rejected; the answer lists every refused device |
| Web UI, test or walk | 400 with the reason; nothing is sent to the device |

A test request without `snmp_version` means v2c, so a FIPS build refuses it.

A refused device that an ordinary build stored in the web UI stays listed and
can be deleted. It is not polled, tested or walked. An update is accepted only
if it gives the device permitted settings.

`config.example.yaml` has an SNMPv2c device and an SNMPv3 device with SHA-1, so
a FIPS build refuses it as shipped. Change those devices first.

An ordinary build accepts MD5, SHA-1 and DES, because old devices offer nothing
else.

`/ws` is absent because the WebSocket handshake (RFC 6455) requires SHA-1. Poll
the REST API instead.

## How it is built

- The `fips` tag removes the code that selects a refused algorithm.
  `internal/snmp/v3_legacy.go` registers MD5, SHA-1 and DES and has the
  constraint `!fips`.
- `internal/snmppolicy` lists what the build refuses and why. `Device.Validate`,
  the control API, and the web UI's device store, import and SNMP probe call
  `snmppolicy.Check`, which returns a `*snmppolicy.RefusedError`. The list is empty in an ordinary build.
- `internal/webui/api/websocket_fips.go` supplies the 501 answer.
- `GODEBUG=fips140=only` makes the runtime refuse an operation that is not
  approved, also in the standard library and in dependencies.

The binary still links packages such as `crypto/md5`, because its dependencies
import them. The guarantee is that go-netmon does not select them and that the
runtime refuses them. Both parts are necessary.

## CI

The `fips` job in `.github/workflows/ci.yml` builds and tests with the `fips`
tag, `GOFIPS140=latest` and `GODEBUG=fips140=only`. It runs on a push to `main`,
on `workflow_dispatch`, and on a pull request with the label `ci:full`. The
release workflow has its own required FIPS job.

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
GOFIPS140=latest go build -tags fips ./...
GOFIPS140=latest GODEBUG=fips140=only go test -count=1 -tags fips ./...
```
