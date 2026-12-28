### Fixed

- **cli**: `netmon device test --snmp-timeout` now limits the test of an `--address`, up to the server's 8 seconds. With a configured device the flag is refused instead of ignored. ([#36](../../issues/36))
- **cli**: `netmon monitor <device> --refresh` resolves object names again after a failed MIB lookup instead of showing raw metric names for the rest of the session. ([#36](../../issues/36))
- **cli**: `netmon monitor <device> --refresh` no longer fetches every MIB of the device again on each frame while one of them cannot be read; it asks again only for that one, at most a minute apart. ([#36](../../issues/36))
- **cli**: `netmon device walk --json` exits `1` when the walk failed; the JSON document is still written. ([#36](../../issues/36))
- **cli**: `profile show`, `device show` and `monitor <device>` report a failed lookup under `--json` in `mibs_error`, `devices_error`, `profiles_error` or `status_error`. ([#36](../../issues/36))
- **cli**: `--timeout 0` means no limit instead of failing every command at once. ([#36](../../issues/36))
- **cli**: Table output no longer cuts a value in the middle of a non-ASCII character. ([#36](../../issues/36))
