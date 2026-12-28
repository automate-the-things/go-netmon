package loader

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// captureLog collects what the default logger writes until the test ends.
//
// Later lines go to stderr through a handler of their own: slog's initial
// logger, once replaced, would keep writing to the buffer.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()

	var buf bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil))) })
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

// An import loads the uploaded file into the parser first, and the objects come from that file.
func TestLoadModuleUsesTheFileTheParserHolds(t *testing.T) {
	other := strings.NewReplacer("FIXTURE-MIB", "SOME-OTHER-MIB", "999999", "999998").Replace(fixtureMIB)

	for name, files := range map[string]map[string]string{
		"another module's file has its name": {"FIXTURE-MIB.txt": other},
		"another file declares it":           {"a-fixture.txt": fixtureMIB},
		"both":                               {"FIXTURE-MIB.txt": other, "a-fixture.txt": fixtureMIB},
	} {
		t.Run(name, func(t *testing.T) {
			mibs := t.TempDir()
			for file, content := range files {
				writeMIBFile(t, mibs, file, content, time.Now())
			}
			uploaded := writeMIBFile(t, mibs, "uploaded.txt", editedFixtureMIB, time.Now())

			l, _ := newLoader(t, nil, mibs)
			// Twice: the second import finds a stored module.
			for range 2 {
				if _, err := l.parser.LoadUploadedFile(uploaded, nil); err != nil {
					t.Fatalf("LoadUploadedFile: %v", err)
				}
				if err := l.LoadModule("FIXTURE-MIB"); err != nil {
					t.Fatalf("LoadModule: %v", err)
				}
				if info, err := l.GetStorage().GetModule("FIXTURE-MIB"); err != nil || info.Path != uploaded {
					t.Errorf("stored %+v, %v, want the module of %s", info, err, uploaded)
				}
				if !hasSecondScalar(l) {
					t.Error("the objects are not those of the uploaded file")
				}
			}
		})
	}
}

// A changed module is read again from the file it came from, although another file declares it too.
func TestLoadKeepsTheFileAStoredModuleCameFrom(t *testing.T) {
	importer := strings.NewReplacer(
		"FIXTURE-MIB", "IMPORTER-MIB", "fixture", "importer", "999999", "999997",
		"FROM SNMPv2-SMI;", "FROM SNMPv2-SMI\n    fixtureMIB FROM FIXTURE-MIB;",
	).Replace(fixtureMIB)

	for name, tc := range map[string]struct {
		file, copied string
		autoLoad     []string
	}{
		"copy with another name":               {"b-fixture.txt", "a-fixture.txt", nil},
		"copy named after the module":          {"vendor.txt", "FIXTURE-MIB.txt", nil},
		"copy named after an auto_load module": {"vendor.txt", "FIXTURE-MIB.txt", []string{"FIXTURE-MIB"}},
		"copy read before as an import":        {"vendor.txt", "FIXTURE-MIB.txt", []string{"IMPORTER-MIB"}},
		"both named after the module":          {"FIXTURE-MIB.txt", "FIXTURE-MIB.mib", nil},
	} {
		t.Run(name, func(t *testing.T) {
			store := filepath.Join(t.TempDir(), "mib-storage")
			mibs := t.TempDir()
			path := writeMIBFile(t, mibs, tc.file, fixtureMIB, time.Now().Add(-time.Hour))
			storeFixture(t, store, mibs)
			writeMIBFile(t, mibs, tc.copied, fixtureMIB, time.Now().Add(-2*time.Hour))
			writeMIBFile(t, mibs, "IMPORTER-MIB.txt", importer, time.Now().Add(-time.Hour))

			// The second edit is only noticed if the first one kept the source.
			for _, content := range []string{editedFixtureMIB, fixtureMIB} {
				writeMIBFile(t, mibs, tc.file, content, time.Now().Add(time.Hour))
				l, closeLoader := restartLoader(t, store, tc.autoLoad, mibs)
				if err := l.Load(); err != nil {
					t.Fatalf("Load: %v", err)
				}
				if got, want := hasSecondScalar(l), content == editedFixtureMIB; got != want {
					t.Errorf("second scalar stored = %v, want %v", got, want)
				}
				wantSource(t, l, "FIXTURE-MIB", path)
				closeLoader()
			}
		})
	}
}

// gosmi cannot open a file behind one of the same name, so the stored copy stays instead of taking the other file's objects.
func TestLoadKeepsAStoredModuleWhoseFileIsHidden(t *testing.T) {
	store := filepath.Join(t.TempDir(), "mib-storage")
	first, second := t.TempDir(), t.TempDir()
	path := writeMIBFile(t, second, "FIXTURE-MIB.txt", fixtureMIB, time.Now().Add(-time.Hour))
	storeFixture(t, store, second)
	writeMIBFile(t, first, "FIXTURE-MIB.txt", editedFixtureMIB, time.Now().Add(-time.Hour))
	writeMIBFile(t, second, "FIXTURE-MIB.txt", fixtureMIB, time.Now().Add(time.Hour))

	l, _ := restartLoader(t, store, nil, first, second)
	logged := captureLog(t)
	if err := l.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if hasSecondScalar(l) {
		t.Error("the stored module was replaced by another file's")
	}
	wantSource(t, l, "FIXTURE-MIB", path)
	if !strings.Contains(logged.String(), path) {
		t.Errorf("the log does not name %s:\n%s", path, logged)
	}
}

// A stored module moves to the file that declares it when its own file now declares another module.
func TestLoadFollowsAModuleToAnotherFile(t *testing.T) {
	store := filepath.Join(t.TempDir(), "mib-storage")
	mibs := t.TempDir()
	writeMIBFile(t, mibs, "vendor.txt", fixtureMIB, time.Now().Add(-time.Hour))
	storeFixture(t, store, mibs)
	writeMIBFile(t, mibs, "vendor.txt", otherFixture("NEW-MIB"), time.Now().Add(time.Hour))
	path := writeMIBFile(t, mibs, "moved.txt", editedFixtureMIB, time.Now())

	l, _ := restartLoader(t, store, nil, mibs)
	if err := l.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}
	wantSource(t, l, "FIXTURE-MIB", path)
	if l.HasModule("NEW-MIB") {
		t.Error("Load stored a module nobody asked for")
	}
}

// otherFixture is fixtureMIB as another module with its own objects.
func otherFixture(module string) string {
	return strings.NewReplacer("FIXTURE-MIB", module, "fixture", "other", "999999", "999998").Replace(fixtureMIB)
}

// wantSource checks that module is stored with objects and came from path.
func wantSource(t *testing.T, l *Loader, module, path string) {
	t.Helper()

	info, err := l.GetStorage().GetModule(module)
	if err != nil {
		t.Errorf("%s is not stored: %v", module, err)
		return
	}
	if info.Path != path {
		t.Errorf("%s came from %s, want %s", module, info.Path, path)
	}
	if oids, err := l.GetStorage().ListModuleOIDs(module); err != nil || len(oids) == 0 {
		t.Errorf("%s has %d objects, %v", module, len(oids), err)
	}
}

// A file named after one module that declares another does not stand for the first, in either order.
func TestAMisnamedFileDoesNotMaskAModule(t *testing.T) {
	loads := map[string]func(*Loader, string) error{
		"EnsureModule":        (*Loader).EnsureModule,
		"EnsureModuleCurrent": (*Loader).EnsureModuleCurrent,
		"LoadModule":          (*Loader).LoadModule,
	}
	for name, load := range loads {
		for _, order := range [][]string{{"FIXTURE-MIB", "OTHER-MIB"}, {"OTHER-MIB", "FIXTURE-MIB"}} {
			t.Run(name+"/"+order[0]+" first", func(t *testing.T) {
				mibs := t.TempDir()
				misnamed := writeMIBFile(t, mibs, "OTHER-MIB.txt", fixtureMIB, time.Now())
				vendor := writeMIBFile(t, mibs, "vendor.txt", otherFixture("OTHER-MIB"), time.Now())

				l, _ := newLoader(t, nil, mibs)
				for _, module := range order {
					if err := load(l, module); err != nil {
						t.Fatalf("load %s: %v", module, err)
					}
				}
				wantSource(t, l, "FIXTURE-MIB", misnamed)
				wantSource(t, l, "OTHER-MIB", vendor)
			})
		}
	}
}

// A device's module is selected by its declared name, so a file name is reported and not taken for success.
func TestEnsureModuleRejectsAFileName(t *testing.T) {
	mibs := t.TempDir()
	path := writeMIBFile(t, mibs, "renamed-fixture.txt", fixtureMIB, time.Now())
	l, _ := newLoader(t, nil, mibs)

	check := func(when string) {
		t.Helper()
		var source *ModuleSourceError
		err := l.EnsureModule("renamed-fixture")
		if !errors.As(err, &source) || source.Module != "FIXTURE-MIB" || source.Path != path {
			t.Errorf("EnsureModule %s = %v, want a *ModuleSourceError for FIXTURE-MIB in %s", when, err, path)
		}
	}
	check("before the module is stored")
	if l.HasModule("FIXTURE-MIB") {
		t.Error("EnsureModule stored a module nobody asked for")
	}
	if err := l.EnsureModuleCurrent("renamed-fixture"); err != nil {
		t.Fatalf("EnsureModuleCurrent: %v", err)
	}
	wantSource(t, l, "FIXTURE-MIB", path)
	check("after the module is stored")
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
