# Using generated dashboards

> **Status: NORMATIVE** · Scope: dashboards in the web UI and Grafana · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

## In the web UI

Assign MIBs to a device, then open **Dashboard** and pick the device. Nothing has
to be generated or saved. See [using the web UI](../web-ui/user.md).

Charts without names or units mean the metric catalog is missing. Set
`prometheus.emit_metric_catalog: true` on exactly one poller.

## In Grafana

1. With the Compose stack running, generate the files:

   ```bash
   curl -X POST http://localhost:9080/api/dashboards/generate
   ```

2. Open Grafana at http://localhost:3000 and look in the **SNMP** folder. New
   files appear within about 10 seconds. No restart is needed.

Generate again after you import MIBs. Generating replaces any edits, so save an
edited copy under another name.

To write files for selected modules, use [the command](cli.md). The command and the
endpoint name some files differently, for example `IF-MIB.json` and `if-mib.json`.
Grafana takes both for the same dashboard, so keep only one of them in the
directory.

## See all interfaces

Each chart draws one line per interface. The legend shows the device, interface
name and interface index, for example `router-01 - Gi0/0 [10]`. The name is empty
when the device reports none.

- To see every interface, set **interface** to **All**.
- To see one, pick it in **interface**, or click its legend entry.
- If a table that is not about interfaces is empty, set **interface** to **All**.

If only one line shows, widen the time range and check the **device** choice.

## Useful queries

All interfaces of a device, in bits per second:

```promql
rate(snmp_ifInOctets{device="router-01"}[5m]) * 8
```

One interface:

```promql
rate(snmp_ifInOctets{device="router-01",ifindex="10"}[5m]) * 8
```

The names behind the indexes:

```promql
count by (ifindex, ifname) (snmp_ifInOctets{device="router-01"})
```

## No data in a panel

1. Check that the device polls the object. See
   [choose what a device polls](../web-ui/user.md#choose-what-a-device-polls).
2. Query the metric, for example `snmp_ifInOctets`, in Prometheus.
3. Check that its `device` label matches the dashboard's **device** choice.
