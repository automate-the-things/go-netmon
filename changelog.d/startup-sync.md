### Fixed

- **startup-sync**: A device named both in the web UI and in the local configuration file is polled once, with the web UI's settings, instead of twice. ([#36](../../issues/36))
- **startup-sync**: The poller's log says how many of the web UI's devices were added, how many failed and how many are disabled, instead of reporting every one as synchronized. ([#36](../../issues/36))
- **startup-sync**: An SNMPv1 device registered in the web UI is polled again after the poller restarts, instead of being skipped as invalid. A FIPS build still refuses it. ([#36](../../issues/36))
