# Web UI packages

> **Status: REFERENCE** · Last verified: 2026-12-23
> Map of the Go packages behind `cmd/webui`.

| Package | Does |
|---|---|
| `api` | HTTP API and server: routes, handlers and the live update endpoint `/ws` |
| `alarm` | evaluates the alarm rules |
| `client` | calls the poller's control API |
| `provider` | gives the API access to the MIB loader and store |
| `storage` | stores devices, profiles and other records in Pebble |
| `websocket` | sends live updates to connected browsers |
| `static` | the web page (`index.html`, `js/`); `assets.go` embeds it in the binary |

The routes are registered in `api/server.go`. FIPS builds use
`api/websocket_fips.go` in place of `api/websocket.go`.

Do not run a formatter on `static/js/app.js`. See
[CONTRIBUTING.md](../../CONTRIBUTING.md#testing).

## Documentation

- [docs/web-ui/user.md](../../docs/web-ui/user.md): using the web UI
- [docs/web-ui/architecture.md](../../docs/web-ui/architecture.md) and
  [engineering.md](../../docs/web-ui/engineering.md): how it is built
- [docs/web-ui/api.md](../../docs/web-ui/api.md) and
  [docs/api/api.md](../../docs/api/api.md): the HTTP API
- [docs/dashboard-generation/](../../docs/dashboard-generation/engineering.md):
  how dashboards are generated
- [docs/alarms/user.md](../../docs/alarms/user.md): alarm rules

## Tests

`make test-webui` runs every package here. `make test-webui-api`,
`test-webui-client`, `test-webui-storage` and `test-webui-websocket` run one
each. `make coverage-webui` writes an HTML coverage report.
