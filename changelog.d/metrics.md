### Fixed

- **metrics**: The metric catalog and device samples no longer reach the remote-write endpoint at the same time: one sender writes both, in turn. A catalog row the endpoint would refuse as out of order no longer costs the rest of the catalog. ([#2](../../issues/2))
