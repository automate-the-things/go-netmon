# Alarms API

> **Status: NORMATIVE** · Scope: `GET /api/alarms` · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

`GET /api/alarms` answers `200` with the alarms raised now, and has no
parameters.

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
      "labels": {"device": "core-01", "ifdescr": "GigabitEthernet0/0/5", "ifindex": "8"},
      "value": 2,
      "since": "2026-01-01T00:00:00Z"
    }
  ],
  "count": 1,
  "configured": 6
}
```

`since` is when the rule first returned the series, before any `for` period ends.
An alarm that clears and returns gets a new one. `labels` holds every label of the
series, and `device` repeats its `device` label. `unevaluated` is the number of rules that failed in the last round,
and is absent when it is zero.
