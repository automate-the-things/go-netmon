package poller

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/mib/loader"
	"github.com/jeremyhahn/go-netmon/internal/testsupport"
)

// assignedMIB is a module with one scalar per name in scalars.
func assignedMIB(scalars ...string) string {
	var b strings.Builder
	b.WriteString(`ASSIGNED-MIB DEFINITIONS ::= BEGIN

IMPORTS
    MODULE-IDENTITY, OBJECT-TYPE, Integer32, enterprises
        FROM SNMPv2-SMI;

assignedMIB MODULE-IDENTITY
    LAST-UPDATED "202601010000Z"
    ORGANIZATION "go-netmon tests"
    CONTACT-INFO  "none"
    DESCRIPTION   "A module assigned to a device."
    ::= { enterprises 999998 }
`)
	for i, name := range scalars {
		b.WriteString("\n" + name + ` OBJECT-TYPE
    SYNTAX      Integer32
    MAX-ACCESS  read-only
    STATUS      current
    DESCRIPTION "A scalar."
    ::= { assignedMIB ` + string(rune('1'+i)) + " }\n")
	}
	b.WriteString("\nEND\n")
	return b.String()
}

// startLoader opens and loads a loader over store as a starting poller does, with nothing in auto_load; close is idempotent.
func startLoader(t *testing.T, store, mibs string) (*loader.Loader, func()) {
	t.Helper()

	l, err := loader.New(&config.MIBConfig{
		Paths:       append(testsupport.MIBDirs("standard"), mibs),
		StoragePath: store,
	})
	if err != nil {
		t.Fatalf("create MIB loader: %v", err)
	}
	var once sync.Once
	closeLoader := func() { once.Do(func() { _ = l.Close() }) }
	t.Cleanup(closeLoader)
	if err := l.Load(); err != nil {
		t.Fatalf("load MIBs: %v", err)
	}
	return l, closeLoader
}

// assignModule is each way a module name reaches a starting poller.
var assignModule = map[string]func(t *testing.T, p *Poller){
	"enabled module": func(t *testing.T, p *Poller) {
		err := ApplyConfiguration(context.Background(), p, &ConfigResponse{MIBModules: []MIBConfig{
			{Name: "NO-SUCH-MIB", Enabled: true},
			{Name: "ASSIGNED-MIB", Enabled: true},
			{Name: "IF-MIB", Enabled: false},
		}})
		if err != nil {
			t.Fatalf("ApplyConfiguration: %v", err)
		}
	},
	"device module": func(_ *testing.T, p *Poller) {
		p.hydrateModules(context.Background(), &config.Device{Name: "core-01", Modules: []string{"ASSIGNED-MIB"}})
	},
}

func assignedSelection(t *testing.T, l *loader.Loader) string {
	t.Helper()

	selected := storedSelection(t, l, &config.Device{Name: "core-01", Modules: []string{"ASSIGNED-MIB"}})
	names := make([]string, 0, len(selected))
	for _, oid := range selected {
		names = append(names, oid.Name)
	}
	return strings.Join(names, " ")
}

func writeAssignedMIB(t *testing.T, path string, written time.Time, scalars ...string) {
	t.Helper()

	if err := os.WriteFile(path, []byte(assignedMIB(scalars...)), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	if err := os.Chtimes(path, written, written); err != nil {
		t.Fatalf("date %s: %v", path, err)
	}
}

// The start-up path loads the enabled modules, whatever their files are called, and no disabled one.
func TestStartLoadsAnAssignedModuleFromAnyFileName(t *testing.T) {
	for name, assign := range assignModule {
		for _, file := range []string{"ASSIGNED-MIB.txt", "vendor-2026.txt"} {
			t.Run(name+"/"+file, func(t *testing.T) {
				mibs := t.TempDir()
				writeAssignedMIB(t, filepath.Join(mibs, file), time.Now(), "assignedOne")

				l, _ := startLoader(t, filepath.Join(t.TempDir(), "mib-storage"), mibs)
				assign(t, newHydrationPoller(t, l))

				if got := assignedSelection(t, l); got != "assignedOne" {
					t.Errorf("the poller selects %q, want assignedOne", got)
				}
				if l.HasModule("IF-MIB") {
					t.Error("a module that is not enabled was loaded")
				}
			})
		}
	}
}

// A stored module whose file has the assigned module's name does not stand for it.
func TestStartLoadsAnAssignedModuleBehindAMisnamedFile(t *testing.T) {
	other := strings.NewReplacer("ASSIGNED-MIB", "OTHER-MIB", "assignedMIB", "otherMIB", "999998", "999997").
		Replace(assignedMIB("otherOne"))
	for name, assign := range assignModule {
		t.Run(name, func(t *testing.T) {
			mibs := t.TempDir()
			if err := os.WriteFile(filepath.Join(mibs, "ASSIGNED-MIB.txt"), []byte(other), 0o600); err != nil {
				t.Fatalf("write the misnamed file: %v", err)
			}
			writeAssignedMIB(t, filepath.Join(mibs, "vendor.txt"), time.Now(), "assignedOne")

			l, _ := startLoader(t, filepath.Join(t.TempDir(), "mib-storage"), mibs)
			if err := l.EnsureModule("OTHER-MIB"); err != nil {
				t.Fatalf("load OTHER-MIB: %v", err)
			}
			assign(t, newHydrationPoller(t, l))

			if got := assignedSelection(t, l); got != "assignedOne" {
				t.Errorf("the poller selects %q, want assignedOne", got)
			}
		})
	}
}

func TestRestartPollsTheChangedFileOfAnAssignedModule(t *testing.T) {
	for name, assign := range assignModule {
		t.Run(name, func(t *testing.T) {
			store := filepath.Join(t.TempDir(), "mib-storage")
			mibs := t.TempDir()
			file := filepath.Join(mibs, "ASSIGNED-MIB.txt")
			writeAssignedMIB(t, file, time.Now().Add(-time.Hour), "assignedOne")

			before, closeBefore := startLoader(t, store, mibs)
			assign(t, newHydrationPoller(t, before))
			closeBefore()

			writeAssignedMIB(t, file, time.Now().Add(time.Hour), "assignedOne", "assignedTwo")

			after, _ := startLoader(t, store, mibs)
			assign(t, newHydrationPoller(t, after))
			if got := assignedSelection(t, after); got != "assignedOne assignedTwo" {
				t.Errorf("after the restart the poller selects %q, want assignedOne assignedTwo", got)
			}
		})
	}
}
