### Fixed

- **mibs**: `check-oid` opens the configured `mib.storage_path` instead of a fixed container path, takes a `-storage` flag, and no longer creates an empty store when the path does not exist. ([#36](../../issues/36))
- **mibs**: `mib-importer download` refuses a `--concurrency` below 1 instead of hanging or crashing. ([#36](../../issues/36))
- **mibs**: `mib-importer` no longer lists a failed download as a missing MIB when the URL or port contains `404`. ([#36](../../issues/36))
- **mibs**: `mib-importer import` names the downloads that failed, as `download` does. ([#36](../../issues/36))
- **mibs**: `mib-importer` lists and downloads the MIBs of a support list in alphabetical order instead of a random one. ([#36](../../issues/36))
- **mibs**: A MIB store that cannot be read is reported when a device's profile is applied, instead of looking like a profile with no objects. ([#36](../../issues/36))
- **mibs**: A module of which some objects could not be stored is reported as failed and loaded again on the next request, instead of being recorded as complete. ([#36](../../issues/36))
- **mibs**: Closing a MIB store, or failing to open one, releases its block cache of up to 64 MB instead of holding it. ([#36](../../issues/36))
- **mibs**: A MIB upload that is refused or cannot be stored leaves the previously stored file and its objects as they were, instead of keeping the new file. ([#36](../../issues/36))
- **mibs**: MIB imports run one at a time, so a failed one no longer undoes the file of another. It reloads the previous objects from the stored file itself, and says so when that file is missing or declares another module. ([#36](../../issues/36))
- **mibs**: A MIB import stores the objects of the uploaded file, instead of those of an earlier version or of another file that declares the same module. A restart of the web UI is no longer needed before an edited file is refreshed. ([#36](../../issues/36))
- **mibs**: Refreshing a MIB keeps its objects when a module it imports is stored under another file name. If such a module can no longer be loaded, the refresh is refused and names it, instead of removing the objects. ([#36](../../issues/36))
