# Web UI packages

> **Status: NORMATIVE** · Scope: `internal/webui` · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

These packages are the web UI service, whose entry point is `cmd/webui`. The
service manages devices, profiles and MIBs, builds dashboards from Prometheus data
and streams live readings to the browser. It runs apart from the poller.

| Package | Role |
| --- | --- |
| `internal/webui` | Embeds the static files into the binary (`assets.go`) |
| `api` | HTTP routes, dashboards, SNMP probes and walks, timeout budget |
| `alarm` | Evaluates the configured alarm rules against Prometheus |
| `client` | Pushes devices to the poller and reads their status |
| `provider` | Serves parsed MIB definitions |
| `storage` | Devices, profiles, MIB records and assignments, in a Pebble store |
| `websocket` | Subscriptions, streaming rounds and the frame protocol |
| `static` | HTML, CSS and plain JavaScript, with no build step |

## Build and test

```bash
make build-webui      # writes bin/webui
make test-webui       # all packages here
make bench-webui      # benchmarks
make coverage-webui   # HTML coverage report
```

`make test-webui-api`, `-client`, `-storage` and `-websocket` test one package.
Do not run a formatter on `static/js/app.js`; see
[CONTRIBUTING.md](../../CONTRIBUTING.md#testing).

## Documentation

| Page | Content |
| --- | --- |
| [Architecture](../../docs/web-ui/architecture.md) | Shape, data flow, failure behaviour, trust boundaries |
| [Engineering](../../docs/web-ui/engineering.md) | Configuration, storage keys, limits, timeouts, tests |
| [Using the web UI](../../docs/web-ui/user.md) | Starting it, pages, troubleshooting |
| [WebSocket protocol](../../docs/web-ui/api.md) | The live stream |
| [HTTP API](../../docs/api/api.md) | Every HTTP route |
| [Devices](../../docs/devices/engineering.md) | Record rules and poller synchronisation |
| [Alarms](../../docs/alarms/user.md) | Rules and the bell |

The service has no login. Read the
[security posture](../../docs/deployment/architecture.md#6-security-posture) before
you expose its port.
