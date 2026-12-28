### Changed

- **fips**: The `_fips` archives and `-fips` images are built with the Go Cryptographic Module v1.26.0 instead of the one in the Go toolchain. ([#136](../../issues/136))
- **release**: The standard archives and images are built with `GOFIPS140=latest`, so their binaries start with `fips140=on`: approved algorithms run through the module, and others still work. ([#136](../../issues/136))
- **BREAKING** fips: The poller of a FIPS build refuses SNMPv1 and SNMPv2c devices, and refuses MD5, SHA-1 and DES when a device is configured instead of when it is polled; it does not start with such a device in its configuration file. Move those devices to SNMPv3 with SHA-2 authentication, or use the ordinary build. ([#4](../../issues/4))
- **BREAKING** fips: The web UI of a FIPS build refuses to store, import, test or walk such a device, and answers 400 with the reason. A refused device that is already stored stays listed and can be deleted. ([#4](../../issues/4))
