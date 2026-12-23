# Security posture

> **Status: REFERENCE** · Scope: go-netmon · Last verified: 2026-12-23

What a go-netmon deployment defends against, and what it does not.

## The API has no authentication

**Anyone who can reach the web UI can read the SNMP community and SNMPv3
passphrases of every device.** They can also add, change and delete devices and
import MIBs. The routes that return credentials are listed in
[snmp-credentials/architecture.md](../snmp-credentials/architecture.md#web-ui-api),
and the correction is tracked in
[#1](https://github.com/jeremyhahn/go-netmon/issues/1).

The poller's control API and metrics endpoint have no authentication either.
There is no authorization, no rate limit and no TLS on any port. The control API
accepts credentials but does not return them.

The network is the access control. Run go-netmon only on a trusted management
network.

| Service | Default address | Shipped `deploy/config.yaml` |
|---|---|---|
| Web UI | `:8080` | default |
| Poller control API | `0.0.0.0:8080` | `:9080` |
| Poller metrics | `0.0.0.0:9100` | `:9100` |

`docker-compose.yml` publishes the web UI on port 8082. All of these listen on
every interface.

## Recommended deployment

- **Do not publish the ports to the internet.** Every client that reaches a port
  has full control, including other containers and processes on the host.
- **Bind to a private address.** Set `listen_address`, or the flags `-listen`,
  `-api-listen` and `-metrics-listen`, to a management interface or to
  `127.0.0.1`. Use a firewall if you keep the shipped addresses.
- **Use an authenticating reverse proxy** for access from any other network. It
  terminates TLS and authenticates users, and only the proxy reaches the service
  ports. The API has no session, so go-netmon needs no change.
- **Protect the files.** `config.yaml`, the web UI database and every backup
  contain credentials in clear text.

## What is defended

- **SNMP credentials in the poller's memory.** They are sealed with go-enclave
  and opened only for the length of a request. The web UI, the API, the CLI and
  the disk are not covered. See
  [snmp-credentials/architecture.md](../snmp-credentials/architecture.md).
- **Filesystem containment in `netmon-backup`.** Each path is resolved against an
  open directory handle, so a path cannot leave the chosen directory.
  `TestNothingBypassesTheContainment` guards this. See
  [backup-restore.md](backup-restore.md).
- **MIB uploads.** An uploaded file name cannot leave the upload directory or
  follow a symbolic link in it. `TestUploadCannotWriteThroughASymlink` guards
  this.
- **Compose project ownership.** The backup tool refuses a project with a
  container that its compose file did not create, and a volume without the
  project's label.
- **Dependencies.** `make security` runs `govulncheck` and a `trivy` filesystem
  scan. The `security` job in `.github/workflows/ci.yml` runs the same checks.

## Reporting

Report a vulnerability privately as described in
[SECURITY.md](../../SECURITY.md). Do not open a public issue for it.
