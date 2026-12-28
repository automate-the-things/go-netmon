# MIB parser

> **Status: REFERENCE** · Scope: go-netmon · Last verified: 2026-12-27

Package `parser` reads SMIv1 and SMIv2 modules with
[gosmi](https://github.com/sleepinggenius2/gosmi) and returns the metadata of
each object as `mib.OIDMetadata` (`internal/mib/types.go`).
`internal/mib/loader` uses it to import modules, and `netmon` uses it to
validate them (`internal/cli/mib_validate.go`).

[docs/mibs/engineering.md](../../../docs/mibs/engineering.md) section 1 describes
the methods, the fields extracted, the type strings and the handling of
unresolved imports. This page covers use of the package, object classification
and the tests.

## Usage

```go
package main

import (
	"fmt"
	"log"

	"github.com/jeremyhahn/go-netmon/internal/mib/parser"
)

func main() {
	p := parser.New("mibs/standard")
	if err := p.Init(); err != nil {
		log.Fatal(err)
	}
	defer p.Close()

	if _, err := p.LoadModule("IF-MIB"); err != nil {
		log.Fatal(err)
	}

	objects, err := p.ParseModule("IF-MIB")
	if err != nil {
		log.Fatal(err)
	}

	for _, object := range objects {
		if object.IsChartable {
			fmt.Println(object.Name, object.OID, object.ChartType)
		}
	}
}
```

- The parser searches only the paths given to `New`. The modules that a module
  imports must be in them too. `mibs/standard` holds the common ones.
- gosmi finds a module by file name, and keeps each module it has loaded. `Reload`
  makes it read the files again.
- gosmi keeps its state for the whole process. A package lock serializes calls,
  and `Close` or `Reload` on one `Parser` affects every other.
- `GetTableInfo` needs the module to be loaded first.

## Object classes

`determineObjectClass` sets `ObjectClass`. The first matching row wins.

| Class | Object | `IF-MIB` example |
|---|---|---|
| `table_node` | table | `ifTable` |
| `entry_node` | row | `ifEntry` |
| `scalar` | scalar | `ifNumber` |
| `index_column` | column named in the row's `INDEX` | `ifIndex` |
| `metric_column` | counter or gauge column | `ifInOctets` |
| `status_column` | string or enumerated column | `ifOperStatus` |
| `metric_column` | any other column | |
| `unknown` | anything else | |

An index column also has `IsIndex` set, and `IndexFor` holds the OID of its row.

## Chartable objects

`determineChartability` sets `IsChartable` and `ChartType`.

These are never chartable:

- tables, rows, index columns and status columns
- strings, object identifiers and enumerations
- the textual conventions that `isTextualConvention` lists, such as `TimeStamp`
  and `RowStatus`
- bit masks, recognized by their description
- fixed configuration values, recognized by name or description, such as an MTU
  (`isStaticConfigValue`)

Of the rest:

| Type | Chartable | `ChartType` |
|---|---|---|
| counter or `TimeTicks` | yes | `line` |
| gauge or plain integer | only if the name or description contains a measurement word, such as `speed`, `usage` or `count` | `gauge` if the type has a maximum, else `line` |
| other | no | |

The name and description tests are heuristics, so they can misclassify an
object. The web UI chooses its panel types separately, in
`internal/webui/api/catalog.go`. See
[docs/dashboard-generation/architecture.md](../../../docs/dashboard-generation/architecture.md).

`determineDisplayability` sets `IsDisplayable` for scalars and status columns only.

## Tests

| Target | Runs |
|---|---|
| `make test-parser` | the package tests |
| `make test-parser-enhanced` | the classification tests |
| `make integration-test-mibs` | the package tests with the integration tests, which read `mibs/`; `RUN=<pattern>` narrows them |
| `make integration-test-mibs RUN=TestIntegration_CISCO_BGP4_MIB_NoEmptyOIDs` | the check that no `CISCO-BGP4-MIB` object has an empty OID |
| `make integration-test-mibs RUN=TestIntegration_CriticalMIBs` | the integration test of the critical modules |
| `make bench-parser` | the benchmarks |
| `make bench-parser-integration` | the benchmarks with the integration benchmarks |
| `make coverage-parser` | the coverage report |
| `make coverage-parser-integration` | the coverage report with the integration tests |

The unit tests read `mibs/standard` from the repository, and some read every MIB
directory. The integration tests have the `integration` build tag and parse real
modules, among them each one in `mibs/asr1001`, with every MIB directory on the
search path (`allMIBDirs`). A shorter path does not fail the parse: objects whose
imports are missing are lost or have no type. When a test reports such objects,
look first for a directory missing from the search path.

The MIB files are part of the repository, so a missing one fails a test. The
exceptions are three tests in `unresolved_test.go`, which skip when
`mibs/standard/SNMPv2-SMI.txt` is missing.

To print the first `CISCO-BGP4-MIB` objects with their main fields:

```bash
make integration-test-mibs RUN=TestIntegration_DetailedOIDDump
```

## See also

- [docs/mibs/architecture.md](../../../docs/mibs/architecture.md) — how parsed
  modules reach the poller and the web UI
- [docs/reference/README.md](../../../docs/reference/README.md) — the RFCs behind
  SMIv1, SMIv2 and the textual conventions
