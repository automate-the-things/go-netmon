# Using the startup configuration sync

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

The poller can read its devices and MIB modules from the web UI when it starts.
How the sync works is in [engineering.md](engineering.md).

## Enable it

Set `WEBUI_URL` in the poller's environment. With Docker Compose:

```yaml
environment:
  - WEBUI_URL=http://webui:8080
```

On the command line:

```bash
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

The answer contains SNMP credentials, so do not paste it into a ticket. Then look
for `Configuration sync attempt` in the poller's log.

**The poller's API does not answer after a start.** The poller opens its ports
after the sync ends. While the web UI does not answer, that takes at least 30
seconds.

**A device is not polled after the sync.** Look for one of these lines in the
poller's log:

- `Skipping disabled device`: enable the device in the web UI.
- `Warning: invalid device configuration`: correct the setting the line names.
- `Warning: failed to add device`: the line gives the reason.

With none of them, check the device's SNMP credentials and the network path from
the poller to the device.
