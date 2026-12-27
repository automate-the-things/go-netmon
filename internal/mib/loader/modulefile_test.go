package loader

import (
	"bytes"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// captureLog collects what the standard logger writes until the test ends.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()

	var buf bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(previous) })
	return &buf
}

// writeMIBFile writes content to dir/name and dates it, so that no test depends on the clock's resolution.
func writeMIBFile(t *testing.T, dir, name, content string, written time.Time) string {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	if err := os.Chtimes(path, written, written); err != nil {
		t.Fatalf("date %s: %v", name, err)
	}
	return path
}

// storeFixture runs a first process that stores FIXTURE-MIB on demand, not through auto_load.
func storeFixture(t *testing.T, store, mibs string) {
	t.Helper()

	l, closeLoader := restartLoader(t, store, nil, mibs)
	if err := l.EnsureModule("FIXTURE-MIB"); err != nil {
		t.Fatalf("store FIXTURE-MIB: %v", err)
	}
	closeLoader()
}

func hasSecondScalar(l *Loader) bool {
	_, err := l.GetStorage().GetOIDByName("FIXTURE-MIB", "fixtureSecondScalar")
	return err == nil
}

func TestLoadParsesAChangedModuleOutsideAutoLoad(t *testing.T) {
	for name, file := range map[string]string{
		"file named after the module": "FIXTURE-MIB.txt",
		"file named differently":      "renamed-fixture.txt",
	} {
		t.Run(name, func(t *testing.T) {
			store := filepath.Join(t.TempDir(), "mib-storage")
			mibs := t.TempDir()
			writeMIBFile(t, mibs, file, fixtureMIB, time.Now().Add(-time.Hour))
			storeFixture(t, store, mibs)
			writeMIBFile(t, mibs, file, editedFixtureMIB, time.Now().Add(time.Hour))

			l, _ := restartLoader(t, store, []string{"SNMPv2-MIB"}, mibs)
			var steps []string
			l.SetProgress(func(_, total int, module string) {
				if total != 2 {
					t.Errorf("progress total = %d, want 2", total)
				}
				steps = append(steps, module)
			})
			if err := l.Load(); err != nil {
				t.Fatalf("Load: %v", err)
			}

			if !hasSecondScalar(l) {
				t.Error("the changed file was not parsed again")
			}
			if got := strings.Join(steps, " "); got != "SNMPv2-MIB FIXTURE-MIB" {
				t.Errorf("progress reported %q", got)
			}
		})
	}
}

// A changed module that auto_load names, by module or by file, is parsed once and not twice.
func TestLoadParsesAChangedAutoLoadModuleOnce(t *testing.T) {
	for _, autoLoad := range []string{"FIXTURE-MIB", "renamed-fixture"} {
		t.Run(autoLoad, func(t *testing.T) {
			store := filepath.Join(t.TempDir(), "mib-storage")
			mibs := t.TempDir()
			writeMIBFile(t, mibs, "renamed-fixture.txt", fixtureMIB, time.Now().Add(-time.Hour))
			storeFixture(t, store, mibs)
			// Newer than the stored copy, and older than the parse that follows.
			time.Sleep(20 * time.Millisecond)
			writeMIBFile(t, mibs, "renamed-fixture.txt", editedFixtureMIB, time.Now())
			time.Sleep(20 * time.Millisecond)

			l, _ := restartLoader(t, store, []string{autoLoad}, mibs)
			if err := l.Load(); err != nil {
				t.Fatalf("Load: %v", err)
			}
			if !hasSecondScalar(l) {
				t.Error("the changed file was not parsed again")
			}
			if got := l.Revision(); got != 1 {
				t.Errorf("store changed %d times, want 1", got)
			}
		})
	}
}

func TestLoadLeavesAnUnchangedModuleOutsideAutoLoadAlone(t *testing.T) {
	store := filepath.Join(t.TempDir(), "mib-storage")
	mibs := t.TempDir()
	writeMIBFile(t, mibs, "FIXTURE-MIB.txt", fixtureMIB, time.Now().Add(-time.Hour))
	storeFixture(t, store, mibs)

	l, _ := restartLoader(t, store, nil, mibs)
	if err := l.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := l.Revision(); got != 0 {
		t.Errorf("store changed %d times, want 0", got)
	}
}

func TestLoadWarnsOnceAboutAModuleWhoseFileIsGone(t *testing.T) {
	store := filepath.Join(t.TempDir(), "mib-storage")
	mibs := t.TempDir()
	path := writeMIBFile(t, mibs, "FIXTURE-MIB.txt", fixtureMIB, time.Now().Add(-time.Hour))
	storeFixture(t, store, mibs)
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove the MIB file: %v", err)
	}

	l, _ := restartLoader(t, store, []string{"FIXTURE-MIB"}, mibs)
	logged := captureLog(t)
	if err := l.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := l.EnsureModule("FIXTURE-MIB"); err != nil {
		t.Errorf("EnsureModule: %v", err)
	}

	if oids, err := l.GetStorage().ListModuleOIDs("FIXTURE-MIB"); err != nil || len(oids) == 0 {
		t.Errorf("the module lost its objects: %d, %v", len(oids), err)
	}
	if got := l.Revision(); got != 0 {
		t.Errorf("store changed %d times, want 0", got)
	}
	if got := strings.Count(logged.String(), "FIXTURE-MIB.txt"); got != 1 {
		t.Errorf("%d warnings name the missing file, want 1:\n%s", got, logged)
	}
}

func TestEnsureModuleFindsTheFileThatDeclaresTheModule(t *testing.T) {
	for _, file := range []string{
		"fixture-2026.txt",
		"fixture-20260101.MIB", // an extension gosmi does not try by itself
		"fixture.v2.mib",
		"fixture",
	} {
		t.Run(file, func(t *testing.T) {
			mibs := t.TempDir()
			path := writeMIBFile(t, mibs, file, "-- a comment\n\n"+fixtureMIB, time.Now())

			l, _ := newLoader(t, nil, mibs)
			if err := l.EnsureModule("FIXTURE-MIB"); err != nil {
				t.Fatalf("EnsureModule: %v", err)
			}
			info, err := l.GetStorage().GetModule("FIXTURE-MIB")
			if err != nil {
				t.Fatalf("GetModule: %v", err)
			}
			if info.Path != path {
				t.Errorf("loaded from %s, want %s", info.Path, path)
			}
		})
	}
}

// A file that appears, or is rewritten to declare the module, after a failed lookup is found by the next one.
func TestEnsureModuleLooksAgainWhenAFileChanged(t *testing.T) {
	for name, before := range map[string]string{
		"new file":       "",
		"rewritten file": strings.ReplaceAll(fixtureMIB, "FIXTURE-MIB", "SOME-OTHER-MIB"),
	} {
		t.Run(name, func(t *testing.T) {
			mibs := t.TempDir()
			if before != "" {
				writeMIBFile(t, mibs, "later.txt", before, time.Now().Add(-time.Hour))
			}
			l, _ := newLoader(t, nil, mibs)

			var loadErr *ModuleLoadError
			if err := l.EnsureModule("FIXTURE-MIB"); !errors.As(err, &loadErr) {
				t.Fatalf("EnsureModule before the file exists = %v, want *ModuleLoadError", err)
			}

			writeMIBFile(t, mibs, "later.txt", fixtureMIB, time.Now())
			if err := l.EnsureModule("FIXTURE-MIB"); err != nil {
				t.Errorf("EnsureModule after the file was written: %v", err)
			}
		})
	}
}

// Of two files that declare a module, the first in search order is used and the choice is logged.
func TestEnsureModuleChoosesTheSameFileOfTwo(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	writeMIBFile(t, second, "a-fixture.txt", editedFixtureMIB, time.Now())
	writeMIBFile(t, first, "c-fixture.txt", editedFixtureMIB, time.Now())
	want := writeMIBFile(t, first, "b-fixture.txt", fixtureMIB, time.Now())

	for range 3 {
		l, closeLoader := newLoader(t, nil, first, second)
		logged := captureLog(t)
		if err := l.EnsureModule("FIXTURE-MIB"); err != nil {
			t.Fatalf("EnsureModule: %v", err)
		}
		info, err := l.GetStorage().GetModule("FIXTURE-MIB")
		if err != nil {
			t.Fatalf("GetModule: %v", err)
		}
		if info.Path != want {
			t.Errorf("loaded from %s, want %s", info.Path, want)
		}
		for _, file := range []string{"a-fixture.txt", "b-fixture.txt", "c-fixture.txt"} {
			if !strings.Contains(logged.String(), file) {
				t.Errorf("the log does not name %s:\n%s", file, logged)
			}
		}
		closeLoader()
	}
}

// A changed module is read again from the file it came from, although another file declares it too.
func TestLoadKeepsTheFileAStoredModuleCameFrom(t *testing.T) {
	store := filepath.Join(t.TempDir(), "mib-storage")
	mibs := t.TempDir()
	path := writeMIBFile(t, mibs, "b-fixture.txt", fixtureMIB, time.Now().Add(-time.Hour))
	storeFixture(t, store, mibs)
	writeMIBFile(t, mibs, "a-fixture.txt", fixtureMIB, time.Now().Add(-time.Hour))
	writeMIBFile(t, mibs, "b-fixture.txt", editedFixtureMIB, time.Now().Add(time.Hour))

	l, _ := restartLoader(t, store, nil, mibs)
	if err := l.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !hasSecondScalar(l) {
		t.Errorf("the change to %s did not reach the store", path)
	}
}

// A file named after the module is the module's file: when it does not parse, no other file replaces it.
func TestEnsureModuleDoesNotReplaceABrokenFileOfThatName(t *testing.T) {
	mibs := t.TempDir()
	writeMIBFile(t, mibs, "FIXTURE-MIB.txt", "FIXTURE-MIB DEFINITIONS ::= BEGIN\nnot a MIB\n", time.Now())
	writeMIBFile(t, mibs, "backup.txt", fixtureMIB, time.Now())

	l, _ := newLoader(t, nil, mibs)
	if err := l.EnsureModule("FIXTURE-MIB"); err == nil {
		t.Error("EnsureModule loaded another file in place of the broken one")
	}
}

// gosmi opens the first file of a name on its search path, so a later one of the same name must not be chosen.
func TestEnsureModuleSkipsAFileHiddenByAnEarlierOne(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	other := strings.ReplaceAll(fixtureMIB, "FIXTURE-MIB", "SOME-OTHER-MIB")
	writeMIBFile(t, first, "same-name.txt", other, time.Now())
	writeMIBFile(t, second, "same-name.txt", fixtureMIB, time.Now())

	l, _ := newLoader(t, nil, first, second)
	if err := l.EnsureModule("FIXTURE-MIB"); err == nil {
		t.Error("EnsureModule reported success for a file gosmi cannot open")
	}
	if l.HasModule("SOME-OTHER-MIB") {
		t.Error("EnsureModule stored a module nobody asked for")
	}
}

func TestDeclaredModule(t *testing.T) {
	for name, tc := range map[string]struct{ content, want string }{
		"plain":                  {"A-MIB DEFINITIONS ::= BEGIN", "A-MIB"},
		"comments and blanks":    {"-- x\r\n\t-- DEFINITIONS\n\nA-MIB -- y\n DEFINITIONS::=BEGIN", "A-MIB"},
		"empty":                  {"", ""},
		"only a comment":         {"-- A-MIB DEFINITIONS", ""},
		"prose":                  {"These are DEFINITIONS", ""},
		"markup":                 {"# A-MIB DEFINITIONS", ""},
		"binary":                 {"\x00\x01A-MIB DEFINITIONS", ""},
		"name only":              {"A-MIB", ""},
		"single dash":            {"- A-MIB DEFINITIONS", ""},
		"longer second word":     {"A-MIB DEFINITIONS-X ::= BEGIN", ""},
		"name past the limit":    {"--" + strings.Repeat("x", maxModuleHeader) + "\nA-MIB DEFINITIONS", ""},
		"name longer than a MIB": {strings.Repeat("x", maxModuleHeader) + " DEFINITIONS", ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := declaredModule(strings.NewReader(tc.content)); got != tc.want {
				t.Errorf("declaredModule = %q, want %q", got, tc.want)
			}
		})
	}
}
