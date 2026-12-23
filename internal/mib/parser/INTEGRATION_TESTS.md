# MIB parser integration tests

> **Status: REFERENCE** · Last verified: 2026-12-23
> What the parser's integration tests check against the MIB files in `mibs/`, and how to run them.

The tests need Go and a checkout. They do not need Docker or a device. They
carry the `integration` build tag, so `make test` does not run them.

How the parser works is in
[docs/mibs/engineering.md](../../../docs/mibs/engineering.md).

## Running

| Command | Runs |
|---|---|
| `make integration-test-parser` | every test in this package, with the `integration` tag |
| `make integration-test-parser-cisco-bgp` | the CISCO-BGP4-MIB test |
| `make integration-test-parser-critical` | the critical modules test |
| `make bench-parser-integration` | every test, then the benchmarks |

To run one test:

```sh
go test -tags=integration ./internal/mib/parser/ -run TestIntegration_EnumValues -v
```

## What is checked

The tests search `standard`, `cisco`, `asr1001`, `vendor` and `r640` under
`mibs/`. A module that a test names and cannot find fails the test.

`parser_integration_test.go`:

| Test (`TestIntegration_...`) | Fails when |
|---|---|
| `LoadAllASR1001MIBs` | a file in `mibs/asr1001` does not load, has no nodes, or loads under another module name |
| `ParseEveryASR1001Module` | parsing a module in `mibs/asr1001` returns an error or panics |
| `CISCO_BGP4_MIB_NoEmptyOIDs`, `IF_MIB_NoEmptyOIDs`, `BGP4_MIB_NoEmptyOIDs` | an object has no numeric OID, or the module has fewer objects than its minimum |
| `TableStructureParsing` | IF-MIB does not have exactly five fully described tables |
| `OIDHierarchy` | an IF-MIB column is not linked to its row and table |
| `ObjectClassification` | a scalar, table, entry, index or metric is classified wrongly |
| `PollableOIDValidation` | a pollable object has no valid numeric OID, or under 10% of a module's objects are pollable |
| `ChartabilityClassification` | a chartable IF-MIB object has no chart type, or an index column is chartable |
| `EnumValues` | the labels of `ifAdminStatus` or `ifOperStatus` are wrong |
| `CriticalMIBs` | one of the five critical modules does not resolve completely |
| `DetailedOIDDump` | one of the first 20 CISCO-BGP4-MIB objects, which it prints, has no numeric OID |

`parser_oid_integration_test.go`:

| Test (`TestIntegration_...`) | Fails when |
|---|---|
| `MIBParsing_NoEmptyOIDs` | IF-MIB, CISCO-BGP4-MIB or SNMPv2-MIB has an empty OID, a known OID is wrong, or an OID does not survive storage |
| `StandardModulesParseCompletely` | SNMPv2-MIB, IF-MIB or IP-MIB loses objects, or a readable object has no type |

## Minimum object counts

| Module | Objects |
|---|---|
| IP-MIB | 293 |
| CISCO-PROCESS-MIB | 190 |
| CISCO-BGP4-MIB | 169 |
| IF-MIB | 91 |
| SNMPv2-MIB | 70 |
| BGP4-MIB | 57 |
| CISCO-MEMORY-POOL-MIB | 33 |

The minimums are set to the count the files give today. When a count drops, find
out which objects were lost before you change the number.
