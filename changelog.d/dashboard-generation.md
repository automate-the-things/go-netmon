### Fixed

- **dashboard-generation**: The **Device** and **Interface** dropdowns of generated Grafana dashboards list their values instead of staying empty. Generate the dashboards again to get them. ([#38](../../issues/38))
- **dashboard-generation**: `mib-importer dashboard generate-all` exits 1 when any dashboard could not be written. It exited 0 before. ([#38](../../issues/38))
