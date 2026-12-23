# Using the startup configuration sync

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

The poller can read its devices and MIB modules from the web UI when it starts.
How the sync works is in [engineering.md](engineering.md).

## Enable it

Set `WEBUI_URL` in the poller's environment:

```bash
# Docker Compose
environment:
  - WEBUI_URL=http://webui:8080

# Command line
export WEBUI_URL=http://webui:8080
./go-netmon
```

There is no configuration key or flag for it. Without `WEBUI_URL` the poller does
not contact the web UI.

## Troubleshooting

**The poller does not sync.** Check that `WEBUI_URL` is set in the poller's
environment and that the web UI answers from there:

```bash
curl http://webui:8080/api/poller/config
```

Then look for `Configuration sync attempt` in the poller's log.

**A device is not polled after the sync.** Look for the two warnings of
`ApplyConfiguration` in the poller's log. Then check the device's SNMP credentials
and the network path from the poller to the device.
