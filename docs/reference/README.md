# Standards reference

> **Status: REFERENCE** · Scope: go-netmon · Last verified: 2026-12-23

The SNMP and MIB RFCs that the code implements or relies on. The protocol comes
from [gosnmp](https://github.com/gosnmp/gosnmp) and the MIB language from
[gosmi](https://github.com/sleepinggenius2/gosmi); the packages below use them.

An RFC that only defines a file under `mibs/`, with no Go code that depends on
it, is not listed.

## Protocol and message formats

| RFC | Title | Used by | Limit |
|---|---|---|---|
| [1157](https://www.rfc-editor.org/rfc/rfc1157) | Simple Network Management Protocol (SNMP) | `internal/snmp/client.go`, `internal/webui/api/snmp_walk.go`: SNMPv1 polling and walks | No GETBULK in v1, so walks use GETNEXT. |
| [1901](https://www.rfc-editor.org/rfc/rfc1901) | Introduction to Community-based SNMPv2 | `internal/snmp/client.go`: SNMPv2c | The community string is sent in clear text. |
| [3411](https://www.rfc-editor.org/rfc/rfc3411) | An Architecture for Describing Simple Network Management Protocol (SNMP) Management Frameworks | `internal/snmp/v3.go`: security levels. `internal/testsupport/usm.go`: test agent engine ID | Privacy without authentication is refused. |
| [3412](https://www.rfc-editor.org/rfc/rfc3412) | Message Processing and Dispatching for the Simple Network Management Protocol (SNMP) | `internal/snmp/v3.go`: SNMPv3 version and message flags | gosnmp encodes the messages. |
| [3416](https://www.rfc-editor.org/rfc/rfc3416) | Version 2 of the Protocol Operations for the Simple Network Management Protocol (SNMP) | `internal/snmp/client.go`: GET and GETBULK. `internal/snmp/types.go`: `NoSuchObject`, `NoSuchInstance` and `EndOfMibView` | Read only: go-netmon sends no SET and receives no notifications. |
| [3417](https://www.rfc-editor.org/rfc/rfc3417) | Transport Mappings for the Simple Network Management Protocol (SNMP) | `internal/snmp/client.go`: SNMP over UDP | UDP only. |

## SNMPv3 security

| RFC | Title | Used by | Limit |
|---|---|---|---|
| [3414](https://www.rfc-editor.org/rfc/rfc3414) | User-based Security Model (USM) for version 3 of the Simple Network Management Protocol (SNMPv3) | `internal/snmp/v3.go`: users, authentication and privacy. `internal/snmp/v3_legacy.go`: HMAC-MD5-96, HMAC-SHA-96 and CBC-DES | The FIPS build leaves out MD5, SHA-1 and DES. See [../fips/engineering.md](../fips/engineering.md). |
| [3826](https://www.rfc-editor.org/rfc/rfc3826) | The Advanced Encryption Standard (AES) Cipher Algorithm in the SNMP User-based Security Model | `internal/snmp/v3.go`: AES-128 privacy | The RFC defines AES-128 only. The AES-192 and AES-256 options are vendor extensions. SNMPv3 encryption fails in the FIPS build. |
| [7860](https://www.rfc-editor.org/rfc/rfc7860) | HMAC-SHA-2 Authentication Protocols in User-Based Security Model (USM) for SNMPv3 | `internal/snmp/v3.go`: SHA-224, SHA-256, SHA-384 and SHA-512 authentication | |

## MIB language

| RFC | Title | Used by | Limit |
|---|---|---|---|
| [1155](https://www.rfc-editor.org/rfc/rfc1155) | Structure and identification of management information for TCP/IP-based internets | `internal/mib/parser`: SMIv1 modules, with the `mandatory` and `optional` status values | gosmi parses the language. |
| [2578](https://www.rfc-editor.org/rfc/rfc2578) | Structure of Management Information Version 2 (SMIv2) | `internal/mib/parser`: SMIv2 modules. `internal/metrics/table_index_cache.go`: table index decoding (section 7.7) | gosmi parses the language. |
| [2579](https://www.rfc-editor.org/rfc/rfc2579) | Textual Conventions for SMIv2 | `internal/mib/displayhint.go`: `DISPLAY-HINT`. `internal/mib/format.go`: `DateAndTime`. `internal/mib/parser`: conventions that are never charted | |
| [4001](https://www.rfc-editor.org/rfc/rfc4001) | Textual Conventions for Internet Network Addresses | `internal/metrics/table_index_cache.go`: `InetAddress` index values | IPv4 and IPv6 only. Zoned addresses and DNS names are not decoded. |

## MIB modules

| RFC | Title | Used by | Limit |
|---|---|---|---|
| [2863](https://www.rfc-editor.org/rfc/rfc2863) | The Interfaces Group MIB | `internal/metrics/ifname_cache.go`: `ifDescr`. `internal/webui/api/server.go`: `ifName`, `ifDescr` and `ifAlias`. `internal/mib/profiles`: `IF-MIB` in every built-in profile | |
| [3418](https://www.rfc-editor.org/rfc/rfc3418) | Management Information Base (MIB) for the Simple Network Management Protocol (SNMP) | `internal/snmp/client.go`, `internal/metrics/exporter.go`, `internal/poller/reachability.go`, `internal/webui/api/snmp_tester.go`: the `system` group, by OID | Go code names only `system` objects. The rest of `SNMPv2-MIB` is polled as any imported module. |
| [3433](https://www.rfc-editor.org/rfc/rfc3433) | Entity Sensor Management Information Base | `internal/metrics/entity_sensor.go`, `internal/metrics/entity_sensor_poll.go`: sensor type, scale, precision, value and status | Scales 14 and 15 follow erratum 2008. See [../metrics/engineering.md](../metrics/engineering.md). |
| [6933](https://www.rfc-editor.org/rfc/rfc6933) | Entity MIB (Version 4) | `internal/metrics/entity_sensor_poll.go`: `entPhysicalDescr` and `entPhysicalName`, to name sensors | No other object is read by name. Obsoletes RFC 4133. |
| [4293](https://www.rfc-editor.org/rfc/rfc4293) | Management Information Base for the Internet Protocol (IP) | `internal/mib/profiles/builtin.go`, `internal/mib/selector/selector.go`: `IP-MIB` | Selected by module name only. |
| [4022](https://www.rfc-editor.org/rfc/rfc4022) | Management Information Base for the Transmission Control Protocol (TCP) | `internal/mib/profiles/builtin.go`: `TCP-MIB` | Selected by module name only. In the generic router profile only. |
| [4113](https://www.rfc-editor.org/rfc/rfc4113) | Management Information Base for the User Datagram Protocol (UDP) | `internal/mib/profiles/builtin.go`: `UDP-MIB` | Selected by module name only. In the generic router profile only. |
