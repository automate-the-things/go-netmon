# Alarms

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

The bell at the top right of the web UI shows what is wrong now. Each alarm
comes from a PromQL rule in the configuration file.

## Write a rule

Rules are in the `alarms:` section of the file that `CONFIG_PATH` names for the
web UI, `/etc/go-netmon/config.yaml` on a native install. The poller ignores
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
| `for` | no | how long the series must be returned before the alarm is raised, such as `90s`, `10m` or `1h30m`. Days (`1d`) are not accepted |

Rules are evaluated at start and then every 15 seconds.

The expression is not parsed when the file is loaded. A wrong expression loads,
and the bell then reports a rule that could not be evaluated. Try the expression
in Prometheus first.

### One alarm per series

`snmp_ifOperStatus == 2` raises one alarm for each interface that is down, and
each has its own labels and start time. An expression that matches many series
fills the bell. Limit it to the interfaces that matter. The shipped
`InterfaceDown` rule selects only interfaces that are administratively up and
have a description, with `snmp_ifAdminStatus == 1` and
`and on(device,ifindex) snmp_ifalias_info{value!=""}`.

### Shipped rules

`deploy/config.yaml` has six: `DeviceUnreachable`,
`MetricsNotReachingPrometheus`, `MetricCatalogNotPublished`,
`BGPPeerNotEstablished`, `MetricNamesNotResolving` and `InterfaceDown`.

`MetricsNotReachingPrometheus` can fire when nothing is wrong, if polls are far
apart. See
[reading the export counters](../metrics/user.md#is-delivery-keeping-up).

## Reload the rules

```
systemctl reload go-netmon-webui      # or: kill -HUP <pid>
```

Only the alarm rules are read again. Every other setting needs a restart.

A file that is not valid keeps the running rules, and the log says why:

```
"level":"ERROR","msg":"Reload refused, keeping the running rules",
"error":"config validation error: alarms[4].severity: must be one of: critical, warning, info"
```

If the configuration does not load when the web UI starts, there are no rules. The
web UI log says why.

An alarm that is still present keeps its start time through a reload. A new or
renamed rule starts its `for` period again.

## Read the bell

| Text | Meaning |
|---|---|
| `6 rules watching` | no rule failed in the last round. Alarms may be firing; the list shows them |
| `No alarm rules are configured` | nothing is watched |
| `2 of 6 rules could not be evaluated` | Prometheus did not answer, or the expression is wrong. **This is not an all-clear** |

A rule that cannot be evaluated keeps the alarms it already raised, and a series
still in its `for` period keeps the time it has waited. The bell has a dashed
border while a rule is in that state.

## Prometheus alerting rules

`deploy/rules/` holds separate rules that Prometheus evaluates. The shipped
`deploy/prometheus.yml` has no Alertmanager target, so those rules notify
nobody. The bell does not send notifications either.

## API

`GET /api/alarms` returns the same list. See [api.md](api.md).
