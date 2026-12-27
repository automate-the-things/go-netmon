### Fixed

- **web-ui**: The web UI store now frees its block cache when it is closed and when opening it fails. ([#36](../../issues/36))
- **web-ui**: Deleting a MIB or a profile now fails, and deletes nothing, when its assignments cannot be read. It used to report success and could leave them behind. ([#36](../../issues/36))
- **web-ui**: Listing a device's MIBs now fails when its assignments cannot be read, instead of returning a shorter list. ([#36](../../issues/36))
