### Fixed

- **web-ui**: Adding a MIB to a profile, removing one, or deleting a profile now reaches the poller for every device on the profile. Those devices used to keep polling the old set until something else changed them. ([#36](../../issues/36))
