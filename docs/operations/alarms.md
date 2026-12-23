# Alarms

> **Status: REFERENCE** · Scope: go-netmon · Last verified: 2026-12-23

The bell at the top right of the web UI shows what is wrong now. Each alarm
comes from a PromQL rule in the configuration file.

## Write a rule

Rules are in the `alarms:` section of the file that `CONFIG_PATH` names for the
web UI, `/etc/go-netmon/config.yaml` on a native install. The collector ignores
this section.

```yaml
alarms:
  - name: DeviceUnreachable
    expr: gonetmon_device_unreachable == 1
    severity: critical
    for: 2m
    summary: A device has stopped answering SNMP
    description: The values on its dashboard are the last ones it reported.
```

| Field | Required | Meaning |
|---|---|---|
| `name` | yes | unique name |
| `expr` | yes | PromQL; one alarm is raised for each series it returns |
| `severity` | yes | `critical`, `warning` or `info`; sets the order and the colour |
| `summary` | no | the line shown first |
| `description` | no | the text under the summary |
| `for` | no | how long the series must be returned before the alarm is raised |

Rules are evaluated at start and then every 15 seconds.

The expression is not parsed when the file is loaded. A wrong expression loads,
and the bell then reports a rule that could not be evaluated. Try the expression
in Prometheus first.

### One alarm per series

`snmp_ifOperStatus == 2` raises one alarm for each interface that is down, and
each has its own labels and start time. An expression that matches many series
fills the bell. Limit it to the interfaces that matter. The shipped
`InterfaceDown` rule selects only interfaces with a description, with
`and on(device,ifindex) snmp_ifalias_info{value!=""}`.

### Shipped rules

`deploy/config.yaml` has six: `DeviceUnreachable`,
`MetricsNotReachingPrometheus`, `MetricCatalogNotPublished`,
`BGPPeerNotEstablished`, `MetricNamesNotResolving` and `InterfaceDown`.

`MetricsNotReachingPrometheus` can fire when nothing is wrong, if polls are far
apart. See
[export-health.md](export-health.md#is-delivery-keeping-up).

## Reload the rules

```
systemctl reload go-netmon-webui      # or: kill -HUP <pid>
```

Only the alarm rules are read again. Every other setting needs a restart.

A file that is not valid keeps the running rules, and the log says why:

```
Reload refused, keeping the running rules: config validation error:
alarms[4].severity: must be one of: critical, warning, info
```

An alarm that is still present keeps its start time through a reload. A new or
renamed rule starts its `for` period again.

## Read the bell

| Text | Meaning |
|---|---|
| `6 rules watching` | rules are evaluated and none fires |
| `No alarm rules are configured` | nothing is watched |
| `2 of 6 rules could not be evaluated` | Prometheus did not answer, or the expression is wrong. **This is not an all-clear** |

A rule that cannot be evaluated keeps the alarms it already raised. The bell has
a dashed border while a rule is in that state.

## Prometheus alerting rules

`deploy/rules/` holds separate rules that Prometheus evaluates. The shipped
`deploy/prometheus.yml` has no Alertmanager target, so those rules notify
nobody. The bell does not send notifications either.

## API

`GET /api/alarms`

```json
{
  "alarms": [
    {
      "id": "...",
      "rule": "InterfaceDown",
      "severity": "warning",
      "summary": "A labeled interface is administratively up and operationally down",
      "description": "...",
      "device": "core-01",
      "labels": {"ifdescr": "GigabitEthernet0/0/5", "ifindex": "8"},
      "value": 2,
      "since": "2026-01-01T00:00:00Z"
    }
  ],
  "count": 1,
  "configured": 6
}
```

`since` is when the alarm was first raised. An alarm that clears and returns gets
a new one. `unevaluated` is the number of rules that failed in the last round,
and is absent when it is zero.
