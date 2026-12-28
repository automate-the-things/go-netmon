# Go client

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-27
> Conflicts with this document are defects. Fix them here first.

`github.com/jeremyhahn/go-netmon/pkg/client` is a Go client for the web UI's
[management API](api.md#management-api). The `netmon` CLI is built on it. It does
not cover the poller control API.

## Example

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/jeremyhahn/go-netmon/pkg/client"
)

func main() {
	c, err := client.New("http://localhost:8080", client.WithTimeout(30*time.Second))
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()

	device := client.Device{
		Name:        "router-1",
		Address:     "router-1.example.com",
		SNMPVersion: "v2c",
		Community:   "public",
		Port:        161,
	}
	client.SetPollInterval(&device, 60)

	created, err := c.CreateDevice(ctx, device)
	if err != nil {
		log.Fatal(err)
	}

	status, err := c.DeviceStatus(ctx, created.ID)
	var apiErr *client.APIError
	switch {
	case errors.As(err, &apiErr) && apiErr.NotFound():
		fmt.Println("not registered with the poller")
	case err != nil:
		log.Fatal(err)
	default:
		fmt.Println(status.Name, status.LastPollSuccess)
	}
}
```

## Construction

| Function | Notes |
|---|---|
| `New(baseURL string, opts ...Option) (*Client, error)` | A bare `host:port` gets `http://`. A bad URL returns `*ConfigError` |
| `WithTimeout(d time.Duration) Option` | Default `DefaultTimeout`, 60 s |
| `WithHTTPClient(hc *http.Client) Option` | Use your own transport |
| `(*Client) BaseURL() string` | The normalised address |

The client sends no credentials, because the API has no authentication.

## Methods

Every method below takes a `context.Context` first. It is omitted here.

### Service

| Method | Endpoint |
|---|---|
| `Health() error` | `GET /api/devices`, response discarded |
| `PollerConfig() (*PollerConfig, error)` | `GET /api/poller/config` |
| `LearnedTables() (map[string]any, error)` | `GET /api/learned-tables` |

### Devices

| Method | Endpoint |
|---|---|
| `ListDevices() ([]Device, error)` | `GET /api/devices` |
| `GetDevice(id int64) (*Device, error)` | `GET /api/devices/{id}` |
| `CreateDevice(device Device) (*Device, error)` | `POST /api/devices` |
| `UpdateDevice(id int64, device Device) (*Device, error)` | `PUT /api/devices/{id}` |
| `DeleteDevice(id int64) error` | `DELETE /api/devices/{id}` |
| `DeviceStatus(id int64) (*DeviceStatus, error)` | `GET /api/devices/{id}/status` |
| `TestDeviceSNMP(id int64) (*SNMPTestResponse, error)` | `POST /api/devices/{id}/test-snmp` |
| `TestSNMP(req SNMPTestRequest) (*SNMPTestResponse, error)` | `POST /api/snmp/test` |
| `WalkDevice(deviceID int64, oid string, limit int) (*SNMPWalkResponse, error)` | `GET /api/devices/{id}/walk` |

`UpdateDevice` replaces the record. Read the device, change it and send it back.
`Community`, `AuthPassword` and `PrivPassword` are write-only: a device that was read
has them empty, and states in `CommunitySet`, `AuthPasswordSet` and `PrivPasswordSet`
whether they are stored. Left empty, they keep the stored values. A change of `Address`
or `Port` must carry every credential the device uses.

A failed SNMP test or walk is returned as a response with `Success` false, not as an
error.

### Device MIBs and profiles

| Method | Endpoint |
|---|---|
| `DeviceMIBs(id int64) (*DeviceMIBs, error)` | `GET /api/devices/{id}/mibs` |
| `AssignMIBToDevice(deviceID, mibID int64) (*MIBAssignmentResult, error)` | `POST /api/devices/{id}/mibs` |
| `RemoveMIBFromDevice(deviceID, mibID int64) error` | `DELETE /api/devices/{id}/mibs/{mibId}` |
| `DeviceMIBAssignment(deviceID, mibID int64) (*MIBAssignment, error)` | `GET .../assignment` |
| `SetDeviceMIBAssignment(deviceID, mibID int64, a MIBAssignment) (*MIBAssignment, error)` | `PUT .../assignment` |
| `EstimateMIBSeries(deviceID, mibID int64) (*MIBSeriesEstimate, error)` | `GET .../estimate` |
| `DeviceMIBObjects(deviceID, mibID int64) (*MIBObjectPlan, error)` | `GET .../objects` |
| `SearchDeviceMIBObjects(deviceID, mibID int64, q PlanQuery) (*MIBObjectPlan, error)` | `GET .../objects`, narrowed |
| `DeviceProfiles(id int64) ([]Profile, error)` | `GET /api/devices/{id}/profiles` |
| `AssignProfileToDevice(deviceID, profileID int64) error` | `POST /api/devices/{deviceId}/profiles/{profileId}` |
| `RemoveProfileFromDevice(deviceID, profileID int64) error` | `DELETE /api/devices/{deviceId}/profiles/{profileId}` |

### Profiles

| Method | Endpoint |
|---|---|
| `ListProfiles() ([]Profile, error)` | `GET /api/profiles` |
| `GetProfile(id int64) (*Profile, error)` | `GET /api/profiles/{id}` |
| `CreateProfile(profile Profile) (*Profile, error)` | `POST /api/profiles` |
| `UpdateProfile(id int64, profile Profile) (*Profile, error)` | `PUT /api/profiles/{id}` |
| `DeleteProfile(id int64) error` | `DELETE /api/profiles/{id}` |
| `ProfileMIBs(id int64) ([]AssignedMIB, error)` | `GET /api/profiles/{id}/mibs` |
| `AddMIBToProfile(profileID, mibID int64) error` | `POST /api/profiles/{id}/mibs` |
| `RemoveMIBFromProfile(profileID, mibID int64) error` | `DELETE /api/profiles/{id}/mibs/{mibId}` |
| `ProfileMIBAssignment(profileID, mibID int64) (*MIBAssignment, error)` | `GET .../assignment` |
| `SetProfileMIBAssignment(profileID, mibID int64, a MIBAssignment) (*MIBAssignment, error)` | `PUT .../assignment` |
| `ProfileDevices(id int64) ([]Device, error)` | `GET /api/profiles/{id}/devices` |

### MIBs

| Method | Endpoint |
|---|---|
| `ListMIBs(availableOnly bool) ([]MIB, error)` | `GET /api/mibs` |
| `SearchMIBs(q MIBQuery) ([]MIB, *Page, error)` | `GET /api/mibs`, narrowed |
| `GetMIB(id int64) (*MIBDetail, error)` | `GET /api/mibs/{id}` |
| `SearchMIBObjects(id int64, q ObjectQuery) (*MIBDetail, error)` | `GET /api/mibs/{id}`, narrowed |
| `MIBTables(id int64) ([]Table, error)` | `GET /api/mibs/{id}/tables` |
| `ImportMIB(path string, tags []string) (*MIB, error)` | `POST /api/mibs/import` |
| `ImportMIBFile(path string, opts MIBImportOptions) (*MIBImportResult, error)` | `POST /api/mibs/import` |
| `SetMIBTags(id int64, tags []string) error` | `PUT /api/mibs/{id}/tags` |
| `DeleteMIB(id int64) error` | `DELETE /api/mibs/{id}` |

### Metrics

| Method | Endpoint |
|---|---|
| `QueryRange(metric, timeRange string) ([]TimeSeries, error)` | `POST /api/metrics/query` |
| `QueryInstant(query string) ([]InstantValue, error)` | `POST /api/metrics/instant` |
| `SystemInfo(device string, fields []string) (*SystemInfo, error)` | `POST /api/metrics/system-info` |

### Configuration

| Method | Endpoint |
|---|---|
| `ExportConfigBundle(opts ConfigExportOptions) ([]byte, error)` | `GET /api/config/export` |
| `ExportConfig(opts ConfigExportOptions) (*Config, error)` | `GET /api/config/export?format=json` |
| `ImportConfigBundle(bundle []byte, opts ConfigImportOptions) (*ImportReport, error)` | `POST /api/config/import` |
| `ImportConfig(doc Config, opts ConfigImportOptions) (*ImportReport, error)` | `POST /api/config/import` |

An import is a dry run unless `ConfigImportOptions.Apply` is true.

### Name resolution

| Method | Notes |
|---|---|
| `ResolveDevice(ref string) (int64, error)` | Name or numeric ID to ID. Names match in any letter case. Listings are cached in the client |
| `ResolveProfile(ref string) (int64, error)` | Same |
| `ResolveMIB(ref string) (int64, error)` | Same |
| `InvalidateDevices()`, `InvalidateProfiles()`, `InvalidateMIBs()` | Drop the cached listing. These take no context |

## Helpers

| Function | Notes |
|---|---|
| `EnabledOf(d Device) bool` | Nil means enabled |
| `SetEnabled(d *Device, enabled bool)` | |
| `PollIntervalOf(d Device) (int, bool)` | The device's own interval, and whether it has one |
| `SetPollInterval(d *Device, seconds int)` | |
| `InheritPollInterval(d *Device)` | Clears the device's own interval |
| `(MIBAssignment) Validate() error` | Checks the filter patterns and refuses a negative `MaxOIDs` |
| `(*Page) More() bool` | Whether entries remain after this page |
| `(DeviceStatus) MarshalJSON() ([]byte, error)` | Omits `next_poll_time` when it is zero |

## Types

JSON names and field meanings are in [api.md](api.md). The API does not send
`DeviceStatus.Address` and the client leaves it empty: a caller that shows it fills
it in from the device record.

| Type | Fields |
|---|---|
| `Device` | `ID`, `Name`, `Address`, `SNMPVersion`, `Community`, `Port`, `CreatedAt`, `Username`, `AuthProtocol`, `AuthPassword`, `PrivProtocol`, `PrivPassword`, `CommunitySet`, `AuthPasswordSet`, `PrivPasswordSet`, `PollInterval *int`, `Enabled *bool`, `EffectivePollInterval`, `Warnings` |
| `DeviceStatus` | `Name`, `Connected`, `LastPollTime`, `LastPollSuccess`, `LastError`, `MetricsCollected`, `PollInterval`, `Tags`, `Unreachable`, `ConsecutiveFailures`, `NextPollTime`, `Address` |
| `DeviceMIBs` | `DirectMIBs`, `AllMIBs` (`[]AssignedMIB`) |
| `Profile` | `ID`, `Name`, `Description`, `CreatedAt` |
| `MIB` | `ID`, `Name`, `FilePath`, `Description`, `ObjectCount`, `Tags`, `ImportedAt`, `RefreshedAt *time.Time` |
| `MIBDetail` | `ID`, `Name`, `FilePath`, `Description`, `ObjectCount`, `ImportedAt`, `Objects`, `Page` |
| `MIBObject` | One MIB object |
| `AssignedMIB` | `MIB` (embedded), `Assignment` |
| `MIBAssignment` | `Enabled`, `IncludeOIDs`, `ExcludeOIDs`, `IncludeNames`, `ExcludeNames`, `MaxOIDs` |
| `MIBAssignmentResult` | `MIB`, `Device`, `Objects`, `Pollable`, `Unresolved`, `Series`, `Warning` |
| `MIBSeriesEstimate` | `MIB`, `Device`, `Series`, `Scalars`, `Columns`, `Instances`, `Exact`, `Explanation` |
| `MIBObjectPlan` | `DeviceID`, `Device`, `MIBID`, `MIB`, `Assignment`, `Source`, `Total`, `Polled`, `Estimate`, `Objects`, `Page` |
| `MIBObjectDecision` | `MIBObject` (embedded), `Kind`, `Polled`, `Reason`, `Series` |
| `MIBImportOptions` | `Tags`, `Replace` |
| `MIBImportResult` | `MIB`, `Replaced`, `Message` |
| `Table` | `TableOID`, `TableName`, `EntryOID`, `EntryName`, `IndexColumn`, `Columns` |
| `ListQuery` | `Search`, `Limit`, `Offset` |
| `MIBQuery` | `ListQuery` (embedded), `AvailableOnly`, `Tag` |
| `ObjectQuery` | `ListQuery` (embedded), `PollableOnly` |
| `PlanQuery` | `ListQuery` (embedded), `PolledOnly` |
| `Page` | `Total`, `Matched`, `Count`, `Offset`, `Limit` |
| `SNMPTestRequest`, `SNMPTestResponse`, `SNMPTestResult` | SNMP test request, answer and one value |
| `SNMPWalkResponse`, `SNMPWalkVarbind` | SNMP walk answer and one value |
| `TimeSeries`, `MetricSample` | `Metric`, `Labels`, `Values`; `Timestamp`, `Value` |
| `InstantValue` | `Metric`, `Value`, `Time` |
| `SystemInfo` | `Device`, `Timestamp`, `Values` |
| `PollerConfig`, `PollerDevice`, `PollerMIB` | `PollerDevice` omits SNMPv3 protocols, passwords and module filters |
| `Config`, `ConfigMIB`, `ConfigProfile`, `ConfigDevice`, `ConfigAssignment` | The configuration document. Its version is `ConfigSchemaVersion`, 1 |
| `ConfigExportOptions` | `DocumentOnly`, `ReferencedMIBsOnly` |
| `ConfigImportOptions` | `Apply` |
| `ImportReport`, `ImportCounts`, `ConfigChange`, `ConfigFieldChange`, `ConfigMIBChange` | What an import did, or would do |

A `ConfigFieldChange` with `Redacted` set, as for a community, names a field that
changes and has empty `From` and `To`.

`ConfigDevice` has no SNMPv3 fields and no `Enabled` field. Sending a document
through `ExportConfig` and `ImportConfig` loses a device's disabled flag. Use the
bundle methods to preserve it.

Change constants: `ConfigActionCreate`, `ConfigActionUpdate`,
`ConfigActionDelete`, `MIBActionImport`, `MIBActionRefresh`, `MIBActionPresent`,
`MIBActionMissing`.

## Errors

Match errors with `errors.As`.

| Type | When |
|---|---|
| `*APIError` | Non-2xx answer. `StatusCode`, `Method`, `Path`, `Body` (first 2048 bytes). `NotFound()` reports a 404 |
| `*ConfigDocumentError` | A refused configuration export or import. `Kind`, `Message`, `Problems`, `MissingModules`, schema versions. `MissingMIBs()` reports missing modules |
| `*ConfigProblem` | One problem in a document. `Scope`, `Subject`, `Field`, `Value`, `Reason` |
| `*TransportError` | The server could not be reached. Unwraps to the cause |
| `*DecodeError` | The answer was not the expected JSON. Unwraps to the cause |
| `*ConfigError` | A bad client setting. `Field`, `Reason` |
| `*NotFoundError` | A name did not resolve. `Kind`, `Name` |
| `*AmbiguousNameError` | A name matched more than one entry. `Kind`, `Name`, `Matches` |
| `*PatternError` | A bad filter pattern. `Field`, `Pattern`, `Err` |
| `*PollIntervalError` | An interval below 1 second. `Device`, `Interval` |

## Endpoints without a method

- `GET /api/devices/status` and `GET /api/devices/status/{name}`
- `POST /api/snmp/walk`
- `GET /api/mibs/{name}`
- `GET /api/alarms`
- `POST /api/dashboards/generate`, `GET /api/devices/{id}/dashboard`, `GET /api/mibs/{id}/dashboard`
- `GET /ws`
- `POST /api/metrics/query` with `start` and `end`
