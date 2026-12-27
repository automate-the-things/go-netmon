### Fixed

- **alarms**: A failed Prometheus query no longer restarts the `for` period of an alarm that is still waiting, so the alarm is raised on time. ([#36](../../issues/36))
