# Entity sensors and optical DOM

> **Status: NORMATIVE** · Scope: go-netmon · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

How go-netmon turns physical sensor readings (optical power, temperature,
voltage, current, fan speed) into correct values. The code is
`internal/metrics/entity_sensor.go` and `entity_sensor_poll.go`.

## Collection

| MIB | Table | Needed for |
|---|---|---|
| `CISCO-ENTITY-SENSOR-MIB` | `entSensorValueTable`, `.1.3.6.1.4.1.9.9.91.1.1.1.1` | Cisco devices |
| `ENTITY-SENSOR-MIB` | `entPhySensorTable`, `.1.3.6.1.2.1.99.1.1.1` | agents that implement RFC 3433 |
| `ENTITY-MIB` | `entPhysicalTable`, `.1.3.6.1.2.1.47.1.1.1.1` | the name of each sensor |

Assign these modules to the device. No sensor is collected without them.
Assigning both sensor modules is safe: a device answers `NoSuchObject` for the
table it does not implement.

## Decoding

A sensor reports an integer, a scale and a precision:

```
quantity = value * 10^(scale exponent) / 10^(fractional digits)
```

For example, `-7328` with scale `milli(8)` and precision 0 is -7.328. `-75` with
scale `units(9)` and precision 1 is -7.5.

### Scale

The exponent is `3 * (scale - 9)` for scales 1 to 17, with one exception
(`Exponent`, `entity_sensor.go:229`):

| Module | Scale 14 | Scale 15 |
|---|---|---|
| `ENTITY-SENSOR-MIB` | 10^15 | 10^18 |
| `CISCO-ENTITY-SENSOR-MIB` | 10^18 | 10^15 |

The modules disagree on these two values. RFC 3433 erratum 2008 corrects the
names `peta` and `exa` in the standard module and keeps the exponents. Do not
merge the two tables: a merged table is wrong by a factor of 1000 for one of the
modules. `TestSensorScaleExponentDiffersOnlyAtFourteenAndFifteen` guards this.

### Precision

| Precision | Effect (`FractionalDigits`, `entity_sensor.go:283`) |
|---|---|
| 1 to 9 | divide by 10^precision |
| 0 | none |
| -8 to -1 | none; the value states accuracy, not scale |

### Refused values

A scale or precision outside its range is refused. The values `1000000000` and
`-1000000000` mean overflow and underflow and are refused, except for `other`,
`unknown` and `specialEnum`, where they are ordinary readings.

A reading that cannot be interpreted is dropped and counted, never published.

## Metrics

The unit is in the metric name.

| Sensor type | Metric |
|---|---|
| `voltsAC(3)`, `voltsDC(4)` | `snmp_entity_sensor_volts` |
| `amperes(5)` | `snmp_entity_sensor_amperes` |
| `watts(6)` | `snmp_entity_sensor_watts` |
| `hertz(7)` | `snmp_entity_sensor_hertz` |
| `celsius(8)` | `snmp_entity_sensor_celsius` |
| `percentRH(9)` | `snmp_entity_sensor_percent` |
| `rpm(10)` | `snmp_entity_sensor_rpm` |
| `cmm(11)` | `snmp_entity_sensor_cubic_meters_per_minute` |
| `dBm(14)` | `snmp_entity_sensor_dbm` |
| `dB(15)` | `snmp_entity_sensor_db` |
| `other(1)`, `unknown(2)`, `truthvalue(12)`, `specialEnum(13)`, undeclared | `snmp_entity_sensor_value` |

The vendored MIBs do not declare `dBm(14)` and `dB(15)`. They are defined in Go,
so the vendored files stay unchanged.

| Label | Source |
|---|---|
| `device` | the device's name |
| `oid` | the instance OID of the value column |
| `entphysicalindex` | the sensor's `entPhysicalIndex` |
| `entphysicalname` | `entPhysicalName`, or `entPhysicalDescr` when it is empty; absent without `ENTITY-MIB` |
| `sensor_type` | the declared type name, or `unrecognized` |

Device tags are added and cannot replace these labels.

The raw value columns `entPhySensorValue` and `entSensorValue` are not exported,
because the number is wrong without its scale. The type, scale, precision and
status columns are exported as ordinary readings.

## Metadata is bounded by the poll

There is no cache. The type, scale, precision, status and name of a reading all
come from the poll that returned the reading (`observeEntitySensors`,
`entity_sensor_poll.go:127`). The metadata in memory is therefore bounded by
what the device answered in that poll, and a reused `entPhysicalIndex` never
inherits the scale or name of an earlier sensor.

Metadata is keyed by module and index, so a reading never uses the other
module's scale. Names are keyed by index, because `ENTITY-MIB` has one table.

When the walk of a metadata column fails, the readings of that poll are dropped
and counted. When the walk of `ENTITY-MIB` fails, they are published without a
name.

## Dropped readings

A reading is published only when its status is `ok(1)`. A missing status is
refused, because the column is mandatory in both MIBs.

`gonetmon_entity_sensor_dropped_total{device,reason}` counts each drop. The
reasons are a closed set:

| Reason | Cause |
|---|---|
| `missing_metadata` | the reading's own module described nothing at this index |
| `missing_type`, `missing_scale`, `missing_precision`, `missing_status` | that column is absent |
| `missing_reading` | the value column has no value |
| `invalid_scale`, `invalid_precision` | the value is out of range |
| `overflow`, `underflow` | the device reported the sentinel |
| `malformed_value` | the value is not a valid integer reading |
| `status_unavailable` | the agent cannot read the sensor now |
| `status_nonoperational` | the agent considers the sensor broken |
| `status_unknown` | any status the MIBs do not declare |

`unknown` is the fallback for an error with no reason. `sensor_type` is also a
closed set. A device therefore cannot create series by answering new values.

`gonetmon_entity_sensor_samples_total` counts published readings and
`gonetmon_entity_sensor_unnamed_total` counts published readings without a name.

## Queries

```promql
snmp_entity_sensor_dbm{device="core-01",entphysicalname=~".*Receive.*"}
snmp_entity_sensor_dbm - snmp_entity_sensor_dbm offset 7d
```

## Tests

| Test | Guards |
|---|---|
| `TestOpticalDOMMatchesMeasuredValues` | real device encodings decode to the right dBm |
| `TestEntitySensorDropReasonsStayBounded`, `TestEntitySensorTypeLabelsStayBounded` | the closed label sets |
| `TestEntitySensorMetadataNeverOutlivesItsPoll`, `TestEntitySensorNameNeverOutlivesItsPoll` | nothing is kept between polls |
