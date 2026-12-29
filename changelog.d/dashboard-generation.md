### Fixed

- **dashboard-generation**: The **Device** and **Interface** dropdowns of generated Grafana dashboards list their values instead of staying empty. Generate the dashboards again to get them. ([#38](../../issues/38))
- **dashboard-generation**: `mib-importer dashboard generate-all` exits 1 when any dashboard could not be written. It exited 0 before. ([#38](../../issues/38))
- **dashboard-generation**: A module that fails while the dashboards of all modules are generated is named, in the output of `generate-all` (which then exits 1) and in the poller's log. It was dropped without a word before. ([#38](../../issues/38))
- **dashboard-generation**: `index.json` no longer lists dashboards whose file could not be written. ([#38](../../issues/38))
- **dashboard-generation**: The help text of `mib-importer dashboard` names `--prometheus-url` for the commands that take it. ([#36](../../issues/36))
- **dashboard-generation**: A dashboard that is generated again keeps the positions and the IDs of its panels. Tables come in the order of their names. ([#36](../../issues/36))
