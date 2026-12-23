# Dashboard generation architecture

> **Status: NORMATIVE** · Scope: web UI dashboards and generated Grafana files · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

## Problem

A device can report hundreds of metrics from any MIB. An operator should get a
useful dashboard without writing one, including for a MIB nobody has seen before.

## Shape

There are two independent generators.

| | Web UI dashboard | Grafana files |
| --- | --- | --- |
| Code | `internal/webui/api/dashboard_gen.go` | `internal/grafana` |
| Built | On each request, for one device | On demand, one file per MIB module |
| Starts from | Metrics the device reports in Prometheus | Objects in the MIB store |
| Meaning comes from | The metric catalog in Prometheus | MIB metadata |
| Output | JSON panels drawn by the browser | Grafana dashboard JSON |

## Web UI dashboard

1. The poller parses the MIBs and publishes what each metric means as the
   [metric catalog](../metrics/architecture.md).
2. The server lists the metric names the device reports.
3. It joins them with the catalog and keeps those of the wanted modules.
4. It builds one panel per metric and groups the panels that share an index into
   tables.
5. The browser draws the panels and subscribes to their queries over the
   [WebSocket](../web-ui/api.md).

No MIB is parsed or read for a request. The server holds the catalog in memory
after its first read.

A metric that no catalog entry describes still gets a panel in the device's
dashboard. It is left out of a single module's dashboard.

## Grafana files

1. The generator reads a module's pollable objects from the MIB store.
2. If Prometheus answers, it keeps the objects that have a series.
3. It builds panels, variables and layout, and writes one JSON file per module.
   The command keeps the module's name as it is; the poller's endpoint writes it
   in lower case with `_` as `-`.
4. Grafana's file provider picks the file up from the provisioned directory.

The generator runs in the `mib-importer dashboard` command and behind the
poller's `POST /api/dashboards/generate`. The store admits one process, so the
command cannot open the poller's store while the poller runs. Use the endpoint
then.

## Rejected alternatives

| Alternative | Why not |
| --- | --- |
| Walk the MIB's objects and ask which have data (web UI) | Metrics the poller derives have no MIB object, so they would be missing. |
| Parse MIBs for each request | Slow, and the poller already publishes the result. |
| Detect tables from name patterns | Fails for vendor MIBs. The index labels state the grouping. |
| Hand-written definitions per MIB | Each new MIB would need code. |
| Join the row name from an info metric in each query | One duplicate on the joined side fails the whole query. The name labels are already on the series. |

## Boundaries

- Neither generator writes to Prometheus or to Grafana's API.
- The web UI dashboard is not stored and cannot be edited.
- Regenerating overwrites edits made to a generated Grafana file. Keep edited
  dashboards in the `manual` directory.
- Without a catalog the web UI dashboard still lists the device's metrics,
  without names or units. It is marked `catalog_unavailable` only when the
  catalog could not be read.
