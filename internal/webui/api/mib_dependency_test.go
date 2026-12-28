package api

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	webuistorage "github.com/jeremyhahn/go-netmon/internal/webui/storage"
)

const (
	depRootMIB = `TEST-DEP-ROOT-SMI DEFINITIONS ::= BEGIN
IMPORTS enterprises FROM SNMPv2-SMI;
testDepRoot OBJECT IDENTIFIER ::= { enterprises 99970 }
TestDepState ::= INTEGER { up(1), down(2) }
END
`
	depMidMIB = `TEST-DEP-MID-SMI DEFINITIONS ::= BEGIN
IMPORTS testDepRoot FROM TEST-DEP-ROOT-SMI;
testDepMid OBJECT IDENTIFIER ::= { testDepRoot 1 }
END
`
	depLeafMIB = `TEST-DEP-LEAF-MIB DEFINITIONS ::= BEGIN
IMPORTS
    OBJECT-TYPE, Integer32, enterprises FROM SNMPv2-SMI
    @IMPORT@;

testDepLeaf OBJECT IDENTIFIER ::= { @PARENT@ 5 }

testDepReading OBJECT-TYPE
    SYNTAX      @SYNTAX@
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "A reading."
    ::= { testDepLeaf 1 }

END
`
	depLeafModule = "TEST-DEP-LEAF-MIB"
	depLeafFile   = "TEST-DEP-LEAF-MIB.my"
	depRootFile   = "root-alias.my"
	depMidFile    = "mid-alias.my"
)

// depLeaf is the leaf module with the given import, parent and syntax.
func depLeaf(imports, parent, syntax string) string {
	return strings.NewReplacer("@IMPORT@", imports, "@PARENT@", parent, "@SYNTAX@", syntax).Replace(depLeafMIB)
}

// dependencyCase is a leaf and the modules it needs, none of them in a file
// called after its module.
type dependencyCase struct {
	name string
	leaf string
	deep bool
	oid  string
	typ  string
}

func dependencyCases() []dependencyCase {
	return []dependencyCase{
		{
			name: "one level",
			leaf: depLeaf("testDepRoot FROM TEST-DEP-ROOT-SMI", "testDepRoot", "Integer32"),
			oid:  "1.3.6.1.4.1.99970.5.1", typ: "Integer32",
		},
		{
			name: "two levels",
			leaf: depLeaf("testDepMid FROM TEST-DEP-MID-SMI", "testDepMid", "Integer32"),
			deep: true,
			oid:  "1.3.6.1.4.1.99970.1.5.1", typ: "Integer32",
		},
		{
			// The leaf names the root last, but the middle module needs it first.
			name: "two levels and one",
			leaf: depLeaf("testDepMid FROM TEST-DEP-MID-SMI TestDepState FROM TEST-DEP-ROOT-SMI", "testDepMid", "TestDepState"),
			deep: true,
			oid:  "1.3.6.1.4.1.99970.1.5.1", typ: "TestDepState",
		},
		{
			name: "type only",
			leaf: depLeaf("TestDepState FROM TEST-DEP-ROOT-SMI", "enterprises 99971", "TestDepState"),
			oid:  "1.3.6.1.4.1.99971.5.1", typ: "TestDepState",
		},
	}
}

// parserStates are what the parser can hold when the leaf is refreshed.
var parserStates = []struct {
	name    string
	prepare func(f *reimportFixture)
}{
	{name: "modules cached", prepare: func(*reimportFixture) {}},
	{name: "after a restart", prepare: func(f *reimportFixture) { f.server.mibLoader.GetParser().Reload() }},
}

// importDependencies imports the modules of tt and then the leaf.
func (f *reimportFixture) importDependencies(t *testing.T, tt dependencyCase) {
	t.Helper()

	files := [][2]string{{depRootFile, depRootMIB}}
	if tt.deep {
		files = append(files, [2]string{depMidFile, depMidMIB})
	}
	for _, file := range append(files, [2]string{depLeafFile, tt.leaf}) {
		if w := f.upload(t, file[0], []byte(file[1]), ""); w.Code != http.StatusCreated {
			t.Fatalf("import %s: status %d, want 201; body: %s", file[0], w.Code, w.Body.String())
		}
	}
	f.assertLeaf(t, tt)
}

// assertLeaf checks the stored reading of the leaf and returns its record.
func (f *reimportFixture) assertLeaf(t *testing.T, tt dependencyCase) *webuistorage.MIB {
	t.Helper()

	object, err := f.objects.GetOID(tt.oid)
	if err != nil {
		t.Fatalf("the stored reading is gone: %v", err)
	}
	if object.Name != "testDepReading" || object.Type != tt.typ {
		t.Errorf("stored object = %s of type %q, want testDepReading of type %q", object.Name, object.Type, tt.typ)
	}
	record, err := f.records.GetMIBByName(t.Context(), depLeafModule)
	if err != nil {
		t.Fatalf("read the leaf's record: %v", err)
	}
	if record.ObjectCount != 2 {
		t.Errorf("ObjectCount = %d, want 2", record.ObjectCount)
	}
	return record
}

// TestReimportKeepsAliasedDependencies checks a refresh of an unchanged module
// keeps its objects when the modules it needs are in files of another name.
func TestReimportKeepsAliasedDependencies(t *testing.T) {
	for _, tt := range dependencyCases() {
		for _, state := range parserStates {
			t.Run(tt.name+"/"+state.name, func(t *testing.T) {
				f := newReimportFixture(t)
				f.importDependencies(t, tt)
				state.prepare(f)

				for range 2 {
					w := f.upload(t, depLeafFile, []byte(tt.leaf), "?replace=true")
					if w.Code != http.StatusOK {
						t.Fatalf("refresh status %d, want 200; body: %s", w.Code, w.Body.String())
					}
					if missing := decodeImportResponse(t, w).UnresolvedImports; len(missing) != 0 {
						t.Errorf("unresolved_imports = %v, want none", missing)
					}
					if f.assertLeaf(t, tt).RefreshedAt == nil {
						t.Error("RefreshedAt is unset after a refresh")
					}
				}
			})
		}
	}
}

// TestReimportWithoutADependency checks a refresh is refused, and changes
// nothing, when a module the stored objects need cannot be loaded again.
func TestReimportWithoutADependency(t *testing.T) {
	const rootModule = "TEST-DEP-ROOT-SMI"
	breaks := []struct {
		name  string
		apply func(t *testing.T, path string)
	}{
		{name: "file is gone", apply: func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatalf("remove the dependency: %v", err)
			}
		}},
		{name: "file does not parse", apply: func(t *testing.T, path string) { writeMIB(t, path, "not a MIB\n") }},
		{name: "file declares another module", apply: func(t *testing.T, path string) { writeMIB(t, path, powerMIB) }},
	}

	for _, tt := range dependencyCases() {
		for _, broken := range breaks {
			for _, state := range parserStates {
				t.Run(tt.name+"/"+broken.name+"/"+state.name, func(t *testing.T) {
					f := newReimportFixture(t)
					f.importDependencies(t, tt)
					root := filepath.Join(f.uploadedDir, depRootFile)
					broken.apply(t, root)
					state.prepare(f)

					changed := strings.Replace(tt.leaf, "A reading.", "A changed reading.", 1)
					// The second refresh finds the parser as the first one left it.
					for range 2 {
						w := f.upload(t, depLeafFile, []byte(changed), "?replace=true")
						if w.Code != http.StatusInternalServerError {
							t.Fatalf("refresh status %d, want 500; body: %s", w.Code, w.Body.String())
						}
						body := w.Body.String()
						if !strings.Contains(body, rootModule) || !strings.Contains(body, "left unchanged") {
							t.Errorf("body does not name %s and the unchanged module:\n%s", rootModule, body)
						}
						if strings.Contains(body, f.uploadedDir) {
							t.Errorf("the response names a server path:\n%s", body)
						}
						if f.assertLeaf(t, tt).RefreshedAt != nil {
							t.Error("a refused refresh stamped RefreshedAt")
						}
						onDisk, err := os.ReadFile(filepath.Join(f.uploadedDir, depLeafFile))
						if err != nil || string(onDisk) != tt.leaf {
							t.Errorf("the stored file was not put back (err = %v)", err)
						}
					}

					writeMIB(t, root, depRootMIB)
					if w := f.upload(t, depLeafFile, []byte(changed), "?replace=true"); w.Code != http.StatusOK {
						t.Fatalf("refresh with the dependency back: status %d, body: %s", w.Code, w.Body.String())
					}
					f.assertLeaf(t, tt)
				})
			}
		}
	}
}

// TestFailedReimportKeepsAliasedDependencies checks the undo of a refresh that
// failed after it replaced the objects brings all of them back.
func TestFailedReimportKeepsAliasedDependencies(t *testing.T) {
	for _, tt := range dependencyCases() {
		t.Run(tt.name, func(t *testing.T) {
			f := newReimportFixture(t)
			f.importDependencies(t, tt)
			f.server.mibLoader = &interruptedLoader{
				MIBLoader: f.server.mibLoader,
				interrupt: func() error { return errors.New("disk full") },
			}

			w := f.upload(t, depLeafFile, []byte(tt.leaf), "?replace=true")
			if w.Code != http.StatusInternalServerError {
				t.Fatalf("status %d, want 500; body: %s", w.Code, w.Body.String())
			}
			if f.assertLeaf(t, tt).RefreshedAt != nil {
				t.Error("a failed refresh stamped RefreshedAt")
			}
		})
	}
}

// TestReimportWithANewMissingImport checks a module that never had the missing
// import is still stored, and reported as degraded.
func TestReimportWithANewMissingImport(t *testing.T) {
	f := newReimportFixture(t)
	if w := f.upload(t, sensorFile, []byte(sensorMIB), ""); w.Code != http.StatusCreated {
		t.Fatalf("import status %d, body: %s", w.Code, w.Body.String())
	}

	w := f.upload(t, sensorFile, []byte(unresolvedSensorMIB), "?replace=true")
	if w.Code != http.StatusOK {
		t.Fatalf("refresh status %d, want 200; body: %s", w.Code, w.Body.String())
	}
	if missing := decodeImportResponse(t, w).UnresolvedImports; len(missing) != 1 || missing[0] != "TEST-ABSENT-SMI" {
		t.Errorf("unresolved_imports = %v, want [TEST-ABSENT-SMI]", missing)
	}
}
