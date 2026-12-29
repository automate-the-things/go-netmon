# go-netmon roadmap

> **Status: REFERENCE** · Last verified: 2026-12-27
> Orders the features in [docs/SPEC.md](docs/SPEC.md) by priority. A linked GitHub issue holds the current status of its item.

## Mission

A standalone SNMP network monitor and central aggregator for network telemetry.
It polls devices over SNMP, imports MIBs, and serves a web UI, an HTTP API and a CLI over the collected state.
It stores state in PebbleDB and writes metrics to Prometheus by remote-write.

## Milestones

- [Dev complete](../../milestone/1) — current; release candidate; no date set
- [Post dev complete](../../milestone/2) — next; no date set

## Complete

- **snmp-polling** — devices are polled in parallel, one worker each — [v0.2.0](../../releases/tag/v0.2.0) — done
- **web-ui** — management pages and a live dashboard — [v0.2.0](../../releases/tag/v0.2.0) — done
- **dashboard-generation** — panels and Grafana files built from the MIBs a device uses — [v0.2.0](../../releases/tag/v0.2.0) — done
- **deployment** — native systemd install and migration — [v0.2.0](../../releases/tag/v0.2.0) — done
- **backup-restore** — backup, verify and restore of a deployed stack — [v0.2.0](../../releases/tag/v0.2.0) — done
- **release** — archives with checksums and provenance, and multi-arch images — [v0.2.0](../../releases/tag/v0.2.0) — done
- **alarms** — PromQL rules raise alarms in the web UI — [v0.2.0](../../releases/tag/v0.2.0) — done
- **snmp-walk** — test and walk a device from the CLI or the API — [v0.2.0](../../releases/tag/v0.2.0) — done
- **series-cost** — a MIB's series are estimated before it is enabled — [v0.2.0](../../releases/tag/v0.2.0) — done
- **cli** — `netmon` and the Go client manage the service — [v0.2.0](../../releases/tag/v0.2.0) — done
- **logging** — structured, configurable logs — [v0.2.0](../../releases/tag/v0.2.0) — done
- **testing** — integration suite pinned to production's Prometheus major version — [#123](../../issues/123) — done

## Now

- **snmp-credentials** — credentials encrypted at rest and returned by no API response — [#1](../../issues/1) — open
- **metrics** — every export counter exists from start — [#2](../../issues/2) — open
- **api** — endpoints serve poller-updated state — [#3](../../issues/3) — open
- **fips** — SNMPv1 and v2c refused, SNMPv3 `authPriv` supported — [#4](../../issues/4) — open

## Next

- **ci** — CI template files current — [#12](../../issues/12) — in review
- **docs** — every page indexed, with a verified banner — release checklist — open
- **devices** — a renamed device stops polling under its old name — release checklist — open
- **startup-sync** — later device and MIB changes reach a running poller — release checklist — open
- **mibs** — a module whose file name differs from its module name is loaded on demand — release checklist — open
- **config-export-import** — devices, profiles and rules move between instances as one archive — release checklist — open
- **docs-match-main** — the SPEC, feature folders, README and references describe what main does — [#20](../../issues/20) — open

## Later

- **qrdb-storage** — the store moves onto go-qrdb as a client — no issue — open

## Future

None.

## Dependencies

- [go-enclave](https://github.com/jeremyhahn/go-enclave), for protected memory holding SNMP credentials.
