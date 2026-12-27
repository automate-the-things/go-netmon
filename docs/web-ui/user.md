# Using the web UI

> **Status: NORMATIVE** · Scope: the web UI's pages · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

The web UI has no login. Keep its port on a trusted network. See
[security posture](../deployment/architecture.md#6-security-posture).

## Start it

With Docker Compose, copy `config.example.yaml` to `config.yaml`, set
`api.listen_address` to `":9080"`, and replace the example devices. Then:

```bash
make run          # the whole stack
make run-webui    # web UI and Prometheus only, no polling
```

Open http://localhost:8082. The stack also publishes:

| Service | Address |
| --- | --- |
| Poller API | http://localhost:9080 |
| Poller metrics | http://localhost:9100/metrics |
| Prometheus | http://localhost:9091 |
| Grafana | http://localhost:3000 |

`make stop` stops the stack. `make stop-webui`, `make restart-webui` and
`make logs-webui` act on the web UI alone.

Without Docker:

```bash
make build-webui
./bin/webui -listen :8080 -prometheus http://localhost:9091 -poller http://localhost:9080
```

Open http://localhost:8080. All options are in
[engineering](engineering.md#configuration). To install on a server without
Docker, see [deployment](../deployment/user.md).

The charts need a browser with internet access, because the chart library loads
from a CDN.

## Monitor a first device

1. Open **MIBs**, choose **Import MIBs**, and upload `.mib`, `.txt` or `.my`
   files of up to 10 MB. Import a MIB's dependencies first.
2. Open **Devices** and choose **Add device**. Give a name, an address, the SNMP
   version and its credentials. The port is 161 unless you change it.
3. Open the device and choose **Test connection**.
4. Choose **Assign MIB**, or **Assign profile** to apply a set of MIBs.
5. Open **Dashboard** and pick the device. Readings appear after the first poll.

## Pages

| Page | Use |
| --- | --- |
| Dashboard | Fleet overview, or one device's live readings |
| Devices | Add, edit, test and delete devices; assign profiles and MIBs |
| Profiles | Named sets of MIBs shared by devices |
| MIBs | Import, tag and delete MIBs |
| Browser | Explore MIB objects, types and descriptions |
| Settings | Refresh interval, configuration export and import, backup commands |

The header shows whether the live stream is connected, and a bell with the
triggered alarms.

## Devices

- For SNMPv3, give the username, the authentication protocol (SHA or MD5) and
  the privacy protocol (AES or DES), with their passwords. When you edit a
  device, a blank community string or password keeps the stored one. To change the
  address or the port, enter the community string or passwords again.
- A FIPS build refuses SNMPv1, SNMPv2c, SHA, MD5 and DES. The form does not offer
  the protocols it permits for authentication, so add such a device with the CLI. See
  [managing devices](../devices/user.md#add-a-device).
- Turn **Polled** off to keep a device without polling it.
- The form has no poll interval field. An interval set through the API is
  cleared when you save the device in the form.
- When you rename a device, the poller stops polling the old name. If the poller
  cannot be reached at that moment, it can go on polling the old name until it
  restarts.
- A device is deleted only when the poller confirms it has stopped polling it.
  If that fails, nothing is deleted. Try again when the poller is reachable.

## Profiles

Choose **Add profile**, open it, and choose **Assign MIB**. Every device with the
profile polls its MIBs. A MIB assigned to the device itself takes precedence
over the same MIB in a profile.

## Choose what a device polls

Each MIB on a device's page has an **Objects** action. It lists the module's
scalars and tables. Table columns are folded under their table, because one walk
returns them all.

| Shown as | Meaning |
| --- | --- |
| Ticked box | Polled. Untick to stop. |
| Unticked box | Removed by a filter or by the object limit. Tick to poll it. |
| Green check, no box | A column collected with its table. Use the table's box. |
| Grey mark, no box | Can never be polled: not readable, or deprecated. |

- **Show** switches between configurable objects, polled only, not polled, and
  all objects. Search also looks inside tables.
- The running total estimates how many series the choice stores.
- **Advanced** shows the filter patterns, one per line. An invalid pattern
  cannot be saved.
- Changing a rule that came from a profile creates a rule for this device only,
  after you confirm.

## Read a dashboard

- With no device picked, the page shows the fleet.
- Pick a device to see one tab per module. **(no module)** holds readings that
  no known module describes.
- A tab starts its live readings when you first open it.
- The time range runs from 6 hours to 1 year.
- A table's first 3 rows are charted. Select up to 8. The selection applies to
  the charts of that table and leaves the others alone.
- A widget waits 30 seconds for its first reading, then shows **No data
  reported**. A late reading still replaces that. A module tab in which nothing
  has reported is hidden.

The refresh interval in **Settings** is 1 to 60 seconds, and applies to your
browser.

## Export, import and back up

**Settings** exports the configuration and imports it. An import shows its plan
before you apply it. An export holds SNMP credentials in clear text. See
[configuration export and import](../config-export-import/user.md) and
[backup and restore](../backup-restore/user.md).

## Troubleshooting

**Disconnected.** Check that the web UI is running. A FIPS build has no live
stream, so it always shows this.

**No data in charts.** Check, in order:

1. The device's state in the fleet overview.
2. **Test connection** on the device's page.
3. That a MIB is assigned and its objects are polled.
4. That Prometheus holds data for the device.

**"No MIBs Assigned" on a device that has MIBs.** The page shows this for any
failed dashboard request. Read `make logs-webui`.

**The device is `not_registered`.** The poller does not hold it. Save the device
again once the poller is reachable.

**A MIB import is refused.** The module already exists. Refresh it in place with
`netmon mib import --update`; its assignments are kept. See
[the CLI](../cli/cli.md).

**Start again with no records.** Stop the web UI and remove its `-db` directory.
This deletes every device, profile and assignment.
