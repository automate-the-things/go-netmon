package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jeremyhahn/go-netmon/pkg/client"
)

// configBundleBytes stands in for an export archive. The CLI never looks inside
// one — it moves bytes between the server and a file — so what matters in these
// tests is that the bytes arrive unaltered.
var configBundleBytes = []byte{0x1f, 0x8b, 0x08, 0x00, 'b', 'u', 'n', 'd', 'l', 'e'}

// configExportHandler serves an export and records what was asked for.
func configExportHandler(body []byte, gotURI *string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		*gotURI = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(body)
	}
}

// configImportHandler answers an import with the given report and records the
// request.
func configImportHandler(t *testing.T, report client.ImportReport, gotURI *string, gotBody *[]byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		*gotURI = r.URL.RequestURI()
		var buf bytes.Buffer
		if _, err := buf.ReadFrom(r.Body); err != nil {
			t.Errorf("read request body: %v", err)
		}
		*gotBody = buf.Bytes()
		respondJSON(t, w, report)
	}
}

func TestConfigExportWritesTheBundleToStdout(t *testing.T) {
	var gotURI string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/config/export", configExportHandler(configBundleBytes, &gotURI))

	env, out := newFakeEnv(t, mux)
	if err := runCommand(t, newConfigCommand(env), "export"); err != nil {
		t.Fatalf("config export: %v", err)
	}

	if !bytes.Equal(out.Bytes(), configBundleBytes) {
		t.Errorf("stdout = %q, want the server's bytes verbatim", out.Bytes())
	}
	if gotURI != "/api/config/export" {
		t.Errorf("requested %q", gotURI)
	}
}

func TestConfigExportNarrowsWhatItAsksFor(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"the whole bundle", []string{"export"}, "/api/config/export"},
		{"the document alone", []string{"export", "--document"}, "/api/config/export?format=json"},
		{"only the modules in use", []string{"export", "--referenced-mibs"},
			"/api/config/export?mibs=referenced"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotURI string
			mux := http.NewServeMux()
			mux.HandleFunc("/api/config/export", configExportHandler([]byte("{}"), &gotURI))

			env, _ := newFakeEnv(t, mux)
			if err := runCommand(t, newConfigCommand(env), tt.args...); err != nil {
				t.Fatalf("config export: %v", err)
			}
			if gotURI != tt.want {
				t.Errorf("requested %q, want %q", gotURI, tt.want)
			}
		})
	}
}

func TestConfigExportWritesAFileAndConfirmsIt(t *testing.T) {
	var gotURI string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/config/export", configExportHandler(configBundleBytes, &gotURI))

	path := filepath.Join(t.TempDir(), "netmon-config.tar.gz")
	env, out := newFakeEnv(t, mux)
	if err := runCommand(t, newConfigCommand(env), "export", "--output", path); err != nil {
		t.Fatalf("config export: %v", err)
	}

	written, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the exported file: %v", err)
	}
	if !bytes.Equal(written, configBundleBytes) {
		t.Errorf("file = %q, want the server's bytes verbatim", written)
	}
	if !strings.Contains(out.String(), path) {
		t.Errorf("output does not name the file it wrote:\n%s", out)
	}

	// An export carries community strings, so it must not be world readable.
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("mode = %o, want 600", perm)
	}
}

func TestConfigExportReportsTheFileAsJSON(t *testing.T) {
	var gotURI string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/config/export", configExportHandler(configBundleBytes, &gotURI))

	path := filepath.Join(t.TempDir(), "netmon-config.tar.gz")
	env, out := newFakeEnv(t, mux)
	env.Opts.JSON = true
	if err := runCommand(t, newConfigCommand(env), "export", "--output", path); err != nil {
		t.Fatalf("config export: %v", err)
	}

	var report changeReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("decode %q: %v", out.String(), err)
	}
	if report.Action != "exported" || report.Ref != path {
		t.Errorf("report = %+v", report)
	}
}

func TestConfigExportReportsAnUnwritableFile(t *testing.T) {
	var gotURI string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/config/export", configExportHandler(configBundleBytes, &gotURI))

	env, _ := newFakeEnv(t, mux)
	err := runCommand(t, newConfigCommand(env), "export",
		"--output", filepath.Join(t.TempDir(), "no-such-directory", "config.tar.gz"))

	var fileErr *ConfigFileError
	if !errors.As(err, &fileErr) {
		t.Fatalf("error = %v, want *ConfigFileError", err)
	}
	if fileErr.Op != "write" {
		t.Errorf("op = %q, want write", fileErr.Op)
	}
}

// exportTo runs "config export --output path" against a server that answers
// with configBundleBytes.
func exportTo(t *testing.T, path string) error {
	t.Helper()
	var gotURI string
	mux := http.NewServeMux()
	mux.HandleFunc("/api/config/export", configExportHandler(configBundleBytes, &gotURI))
	env, _ := newFakeEnv(t, mux)
	return runCommand(t, newConfigCommand(env), "export", "--output", path)
}

// writeOldExport creates a file at path with exactly the given mode.
func writeOldExport(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("Chmod: %v", err)
	}
}

// assertFile checks a file's content and mode.
func assertFile(t *testing.T, path string, want []byte, mode os.FileMode) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s = %q, want %q", path, got, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != mode {
		t.Errorf("%s has mode %o, want %o", path, perm, mode)
	}
}

// assertOnlyFile checks that the export left nothing beside name in dir.
func assertOnlyFile(t *testing.T, dir, name string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != name {
		t.Errorf("directory holds %v, want only %s", entries, name)
	}
}

func TestConfigExportNarrowsTheModeOfAnExistingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.tar.gz")
	writeOldExport(t, path, 0o644)

	// A reader that opened the file while anyone could must not see the export.
	reader, err := os.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = reader.Close() }()

	if err = exportTo(t, path); err != nil {
		t.Fatalf("config export: %v", err)
	}
	assertFile(t, path, configBundleBytes, 0o600)
	assertOnlyFile(t, filepath.Dir(path), "config.tar.gz")

	seen, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if string(seen) != "old" {
		t.Errorf("the file open under the wider mode received %q", seen)
	}
}

func TestConfigExportFollowsASymbolicLink(t *testing.T) {
	for _, exists := range []bool{true, false} {
		t.Run(fmt.Sprintf("target exists %t", exists), func(t *testing.T) {
			dir, targetDir := t.TempDir(), t.TempDir()
			target := filepath.Join(targetDir, "real.tar.gz")
			if exists {
				writeOldExport(t, target, 0o644)
			}
			relative, err := filepath.Rel(dir, target)
			if err != nil {
				t.Fatalf("Rel: %v", err)
			}
			second := filepath.Join(dir, "second")
			first := filepath.Join(dir, "first")
			if err := os.Symlink(relative, second); err != nil {
				t.Fatalf("Symlink: %v", err)
			}
			if err := os.Symlink(second, first); err != nil {
				t.Fatalf("Symlink: %v", err)
			}

			if err := exportTo(t, first); err != nil {
				t.Fatalf("config export: %v", err)
			}
			assertFile(t, target, configBundleBytes, 0o600)
			assertOnlyFile(t, targetDir, "real.tar.gz")
			for _, link := range []string{first, second} {
				if _, err := os.Readlink(link); err != nil {
					t.Errorf("the link was replaced: %v", err)
				}
			}
		})
	}
}

// TestConfigExportReportsALinkLoop guards behavior the earlier code already had.
func TestConfigExportReportsALinkLoop(t *testing.T) {
	path := filepath.Join(t.TempDir(), "loop")
	if err := os.Symlink("loop", path); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	if err := exportTo(t, path); !errors.Is(err, syscall.ELOOP) {
		t.Errorf("error = %v, want ELOOP", err)
	}
}

// TestConfigExportWritesToANamedPipe guards behavior the earlier code already
// had: a pipe is written to and not replaced.
func TestConfigExportWritesToANamedPipe(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Skipf("no named pipes here: %v", err)
	}
	// Opened for both directions, so neither side waits for the other.
	pipe, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	defer func() { _ = pipe.Close() }()

	if err = exportTo(t, path); err != nil {
		t.Fatalf("config export: %v", err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("Lstat: %v", err)
	}
	if info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatalf("the pipe was replaced by a file of mode %v", info.Mode())
	}
	got := make([]byte, len(configBundleBytes))
	if _, err := io.ReadFull(pipe, got); err != nil {
		t.Fatalf("read the pipe: %v", err)
	}
	if !bytes.Equal(got, configBundleBytes) {
		t.Errorf("pipe received %q", got)
	}
}

// TestConfigExportWritesThroughADescriptor covers /dev/stdout redirected to a
// file: the export goes to the open file, which is not replaced.
// It guards behavior the earlier code already had.
func TestConfigExportWritesThroughADescriptor(t *testing.T) {
	redirected, err := os.Create(filepath.Join(t.TempDir(), "redirected"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer func() { _ = redirected.Close() }()

	device := filepath.Join(t.TempDir(), "stdout")
	descriptor := fmt.Sprintf("/dev/fd/%d", redirected.Fd())
	if _, err = os.Stat(descriptor); err != nil {
		t.Skipf("no descriptor files here: %v", err)
	}
	if err = os.Symlink(descriptor, device); err != nil {
		t.Fatalf("Symlink: %v", err)
	}

	if err = exportTo(t, device); err != nil {
		t.Fatalf("config export: %v", err)
	}
	got, err := io.ReadAll(redirected)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if !bytes.Equal(got, configBundleBytes) {
		t.Errorf("the open file received %q", got)
	}
}

// exportProbe is an export whose content fails after its first bytes. While it
// is read it checks that no file in dir but old is open to others.
type exportProbe struct {
	t        *testing.T
	dir, old string
	started  bool
}

func (p *exportProbe) Read(b []byte) (int, error) {
	if !p.started {
		p.started = true
		return copy(b, configBundleBytes), nil
	}
	entries, err := os.ReadDir(p.dir)
	if err != nil {
		p.t.Errorf("ReadDir: %v", err)
	}
	if len(entries) != 2 {
		p.t.Errorf("directory holds %v, want the old file and the new one", entries)
	}
	for _, entry := range entries {
		if entry.Name() != p.old {
			assertFile(p.t, filepath.Join(p.dir, entry.Name()), configBundleBytes, 0o600)
		}
	}
	return 0, errors.New("connection reset")
}

func TestWriteExportKeepsTheOldFileWhenTheWriteFails(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.tar.gz")
	writeOldExport(t, path, 0o644)

	if err := writeExport(path, &exportProbe{t: t, dir: dir, old: "config.tar.gz"}); err == nil {
		t.Error("a failed write returned no error")
	}
	assertFile(t, path, []byte("old"), 0o644)
	assertOnlyFile(t, dir, "config.tar.gz")
}

// procPaths returns paths through /proc that name the file name in dir. The
// working directory becomes dir.
func procPaths(t *testing.T, dir, name string) map[string]string {
	t.Helper()
	if _, err := os.Stat("/proc/self/fd"); err != nil {
		t.Skipf("no /proc here: %v", err)
	}
	t.Chdir(dir)
	opened, err := os.Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = opened.Close() })
	return map[string]string{
		"working directory":    "/proc/self/cwd/" + name,
		"root directory":       "/proc/self/root" + filepath.Join(dir, name),
		"directory descriptor": fmt.Sprintf("/proc/self/fd/%d/%s", opened.Fd(), name),
	}
}

// TestConfigExportReplacesAFileReachedThroughProc guards behavior the earlier
// code already had: an ordinary file named through /proc is replaced as a whole.
func TestConfigExportReplacesAFileReachedThroughProc(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "config.tar.gz")
	for name, path := range procPaths(t, dir, "config.tar.gz") {
		t.Run(name, func(t *testing.T) {
			writeOldExport(t, file, 0o644)
			err := writeExport(path, &exportProbe{t: t, dir: dir, old: "config.tar.gz"})
			if err == nil {
				t.Error("a failed write returned no error")
			}
			assertFile(t, file, []byte("old"), 0o644)
			assertOnlyFile(t, dir, "config.tar.gz")

			if err := exportTo(t, path); err != nil {
				t.Fatalf("config export: %v", err)
			}
			assertFile(t, file, configBundleBytes, 0o600)
			assertOnlyFile(t, dir, "config.tar.gz")
		})
	}
}

// TestConfigExportWritesThroughOnlyADescriptor covers a file of /proc that is
// not a descriptor: it is not written to.
func TestConfigExportWritesThroughOnlyADescriptor(t *testing.T) {
	const path = "/proc/self/comm"
	before, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("no /proc here: %v", err)
	}
	if err = exportTo(t, path); err == nil {
		t.Error("the export was written to a file that cannot be replaced")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !bytes.Equal(after, before) {
		t.Errorf("%s = %q, want %q", path, after, before)
	}
}

// exportChildEnv makes TestExportChild run as the program of a process.
const exportChildEnv = "NETMON_TEST_EXPORT_CHILD"

// TestExportChild says that it runs and then waits until its input ends.
func TestExportChild(t *testing.T) {
	if os.Getenv(exportChildEnv) == "" {
		t.Skip("runs only as a child process")
	}
	fmt.Println("running")
	_, _ = io.Copy(io.Discard, os.Stdin)
}

// startProgram runs the test binary from path until the test ends and returns
// the directory of the process in /proc. It does not use a program of the
// machine: one that exits early leaves a process whose exe link names nothing.
func startProgram(t *testing.T, path string) string {
	t.Helper()
	if _, err := os.Stat("/proc/self/exe"); err != nil {
		t.Skipf("no /proc here: %v", err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatalf("Executable: %v", err)
	}
	// A hard link saves a copy of a large file where the file system allows it.
	if err = os.Link(binary, path); err != nil {
		program, readErr := os.ReadFile(binary)
		if readErr != nil {
			t.Fatalf("ReadFile: %v", readErr)
		}
		if err = os.WriteFile(path, program, 0o700); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}

	cmd := exec.Command(path, "-test.run=^TestExportChild$")
	cmd.Env = append(os.Environ(), exportChildEnv+"=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	// The child waits for the end of this pipe, which stays open until Wait.
	if _, err = cmd.StdinPipe(); err != nil {
		t.Fatalf("StdinPipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || line != "running\n" {
		_ = cmd.Process.Kill()
		t.Fatalf("the child does not run: output %q (%v), %v, stderr %q", line, err, cmd.Wait(), stderr.String())
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return fmt.Sprintf("/proc/%d", cmd.Process.Pid)
}

// TestConfigExportRefusesAnExecutableLink covers the link to the program of a
// process: after an upgrade the path it gives holds another file, or none.
func TestConfigExportRefusesAnExecutableLink(t *testing.T) {
	for _, through := range []string{"exe", "link"} {
		for _, occupied := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, path occupied %t", through, occupied), func(t *testing.T) {
				dir := t.TempDir()
				program := filepath.Join(dir, "program")
				output := startProgram(t, program) + "/exe"

				// The upgrade: another file takes the place of the program.
				upgrade := filepath.Join(dir, "upgrade")
				writeOldExport(t, upgrade, 0o644)
				if err := os.Rename(upgrade, program); err != nil {
					t.Fatalf("Rename: %v", err)
				}
				text, err := os.Readlink(output)
				if err != nil {
					t.Fatalf("Readlink: %v", err)
				}
				files := 1
				if occupied {
					writeOldExport(t, text, 0o644)
					files = 2
				}
				if through == "link" {
					link := filepath.Join(t.TempDir(), "link")
					if err = os.Symlink(output, link); err != nil {
						t.Fatalf("Symlink: %v", err)
					}
					output = link
				}

				if err = exportTo(t, output); !errors.Is(err, errExportLink) {
					t.Errorf("error = %v, want %v", err, errExportLink)
				}
				assertFile(t, program, []byte("old"), 0o644)
				if occupied {
					assertFile(t, text, []byte("old"), 0o644)
				}
				entries, err := os.ReadDir(dir)
				if err != nil {
					t.Fatalf("ReadDir: %v", err)
				}
				if len(entries) != files {
					t.Errorf("directory holds %v, want %d files", entries, files)
				}
			})
		}
	}
}

func TestConfigExportRefusesTheLinkOfARunningProgram(t *testing.T) {
	process := startProgram(t, filepath.Join(t.TempDir(), "program"))
	for _, output := range []string{
		process + "/exe", process + "/task/" + filepath.Base(process) + "/exe", "/proc/self/exe",
	} {
		if err := exportTo(t, output); !errors.Is(err, errExportLink) {
			t.Errorf("%s: error = %v, want %v", output, err, errExportLink)
		}
	}
}

// TestLeadToTheSameFile uses descriptor links, whose text describes the open
// file or directory just as that of exe, cwd, root and map_files does.
func TestLeadToTheSameFile(t *testing.T) {
	if _, err := os.Stat("/proc/self/fd"); err != nil {
		t.Skipf("no /proc here: %v", err)
	}
	for _, kind := range []string{"file", "directory"} {
		t.Run(kind, func(t *testing.T) {
			create := func(path string) {
				t.Helper()
				if kind == "file" {
					writeOldExport(t, path, 0o600)
				} else if err := os.Mkdir(path, 0o700); err != nil {
					t.Fatalf("Mkdir: %v", err)
				}
			}
			check := func(state, link string, want bool) {
				t.Helper()
				text, err := os.Readlink(link)
				if err != nil {
					t.Fatalf("Readlink: %v", err)
				}
				if got := leadToTheSameFile(link, text); got != want {
					t.Errorf("%s: %s and %s lead to the same file: %t, want %t", state, link, text, got, want)
				}
			}

			path := filepath.Join(t.TempDir(), "opened")
			create(path)
			opened, err := os.Open(path)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			defer func() { _ = opened.Close() }()
			link := fmt.Sprintf("/proc/self/fd/%d", opened.Fd())
			check("in place", link, true)

			if err = os.Remove(path); err != nil {
				t.Fatalf("Remove: %v", err)
			}
			check("deleted", link, false)

			text, err := os.Readlink(link)
			if err != nil {
				t.Fatalf("Readlink: %v", err)
			}
			create(text)
			check("another in its place", link, false)

			dangling := filepath.Join(t.TempDir(), "dangling")
			if err = os.Symlink(path, dangling); err != nil {
				t.Fatalf("Symlink: %v", err)
			}
			check("dangling", dangling, true)
		})
	}
}

// TestConfigExportRefusesADeletedDirectory covers a working directory that is
// deleted while another one has the path its link gives.
func TestConfigExportRefusesADeletedDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	paths := procPaths(t, dir, "config.tar.gz")
	delete(paths, "root directory")
	if err := os.Remove(dir); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	other := dir + " (deleted)"
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	file := filepath.Join(other, "config.tar.gz")
	writeOldExport(t, file, 0o644)

	for name, path := range paths {
		if err := exportTo(t, path); !errors.Is(err, errExportLink) {
			t.Errorf("%s: error = %v, want %v", name, err, errExportLink)
		}
		assertFile(t, file, []byte("old"), 0o644)
		assertOnlyFile(t, other, "config.tar.gz")
	}
}

// chainOfLinks returns the first of count symbolic links, each naming the next
// and the last one naming end.
func chainOfLinks(t *testing.T, count int, end string) string {
	t.Helper()
	dir := t.TempDir()
	for i := range count {
		next := fmt.Sprintf("link-%d", i+1)
		if i == count-1 {
			next = end
		}
		if err := os.Symlink(next, filepath.Join(dir, fmt.Sprintf("link-%d", i))); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
	}
	return filepath.Join(dir, "link-0")
}

// TestConfigExportFollowsAChainIntoProc covers a chain that is within the
// kernel's limit of links together with the links of /proc behind it, and one
// that is not: the kernel refuses it, and so does the export.
func TestConfigExportFollowsAChainIntoProc(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "config.tar.gz")
	for name, path := range procPaths(t, dir, "config.tar.gz") {
		t.Run(name, func(t *testing.T) {
			writeOldExport(t, file, 0o644)
			if err := exportTo(t, chainOfLinks(t, maxExportLinks-1, path)); !errors.Is(err, syscall.ELOOP) {
				t.Errorf("error = %v, want ELOOP", err)
			}
			assertFile(t, file, []byte("old"), 0o644)

			if err := exportTo(t, chainOfLinks(t, maxExportLinks/2, path)); err != nil {
				t.Fatalf("config export: %v", err)
			}
			assertFile(t, file, configBundleBytes, 0o600)
			assertOnlyFile(t, dir, "config.tar.gz")
		})
	}
}

// pathsToLink returns paths that lead to link: the link itself, a chain of
// links that ends at it, and paths and chains that pass directory links. These
// stay well below the kernel's limit: near it, a rename elsewhere during the
// lookup can make the kernel report too many links.
func pathsToLink(t *testing.T, link string) map[string]string {
	t.Helper()
	dir, name := filepath.Split(link)
	throughLinks := filepath.Join(chainOfLinks(t, 3, dir), name)
	return map[string]string{
		"the link":                link,
		"a chain":                 chainOfLinks(t, 3, link),
		"a long chain":            chainOfLinks(t, maxExportLinks-2, link),
		"a chain through links":   chainOfLinks(t, 1, throughLinks),
		"a directory of links":    throughLinks,
		"a chain and a long path": chainOfLinks(t, maxExportLinks/2, throughLinks),
	}
}

// onOpen runs before and after each time an export opens its file, until the
// test ends. An error of before is the answer of the kernel.
func onOpen(t *testing.T, before func() error, after func()) {
	t.Helper()
	original := openExport
	t.Cleanup(func() { openExport = original })
	openExport = func(path string, flag int, mode os.FileMode) (*os.File, error) {
		if err := before(); err != nil {
			return nil, &os.PathError{Op: "open", Path: path, Err: err}
		}
		file, err := original(path, flag, mode)
		after()
		return file, err
	}
}

// TestConfigExportObeysTheKernelAboutALink answers for the kernel that a link
// may not be followed. TestConfigExportObeysProtectedSymlinks has a real one.
func TestConfigExportObeysTheKernelAboutALink(t *testing.T) {
	targetDir := t.TempDir()
	file := filepath.Join(targetDir, "config.tar.gz")
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(file, link); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	for _, answer := range []error{syscall.EACCES, syscall.EPERM, syscall.ELOOP} {
		for name, path := range pathsToLink(t, link) {
			t.Run(answer.Error()+"/"+name, func(t *testing.T) {
				onOpen(t, func() error { return answer }, func() {})
				writeOldExport(t, file, 0o644)
				if err := exportTo(t, path); !errors.Is(err, answer) {
					t.Errorf("error = %v, want %v", err, answer)
				}
				assertFile(t, file, []byte("old"), 0o644)
				assertOnlyFile(t, targetDir, "config.tar.gz")
			})
		}
	}
}

// TestConfigExportWritesOnlyTheFileTheKernelOpened replaces a link just before
// or just after the kernel follows it. The export never goes to the second file.
func TestConfigExportWritesOnlyTheFileTheKernelOpened(t *testing.T) {
	for _, replaced := range []string{"before", "after"} {
		for _, name := range []string{"a link", "a chain", "a long chain", "a directory link"} {
			for _, target := range []string{"file", "missing", "pipe"} {
				t.Run(replaced+"/"+name+"/"+target, func(t *testing.T) {
					firstDir, secondDir := t.TempDir(), t.TempDir()
					first := filepath.Join(firstDir, "config.tar.gz")
					second := filepath.Join(secondDir, "config.tar.gz")
					writeOldExport(t, second, 0o644)
					switch target {
					case "file":
						writeOldExport(t, first, 0o644)
					case "pipe":
						if err := syscall.Mkfifo(first, 0o600); err != nil {
							t.Skipf("no named pipes here: %v", err)
						}
						// Opened for both directions, so the export does not wait.
						pipe, err := os.OpenFile(first, os.O_RDWR, 0)
						if err != nil {
							t.Fatalf("OpenFile: %v", err)
						}
						defer func() { _ = pipe.Close() }()
					}

					link := filepath.Join(t.TempDir(), "link")
					from, to, path := first, second, link
					switch name {
					case "a chain":
						path = chainOfLinks(t, 3, link)
					case "a long chain":
						path = chainOfLinks(t, maxExportLinks/2, link)
					case "a directory link":
						from, to, path = firstDir, secondDir, filepath.Join(link, "config.tar.gz")
					}
					point := func(target string) {
						t.Helper()
						if err := os.Remove(link); err != nil && !errors.Is(err, os.ErrNotExist) {
							t.Fatalf("Remove: %v", err)
						}
						if err := os.Symlink(target, link); err != nil {
							t.Fatalf("Symlink: %v", err)
						}
					}
					point(from)
					if replaced == "before" {
						onOpen(t, func() error { point(to); return nil }, func() {})
					} else {
						onOpen(t, func() error { return nil }, func() { point(to) })
					}

					err := exportTo(t, path)
					assertFile(t, second, []byte("old"), 0o644)
					assertOnlyFile(t, secondDir, "config.tar.gz")
					if target == "missing" {
						if err == nil {
							t.Error("the export followed a link that changed")
						}
						if _, statErr := os.Lstat(first); !errors.Is(statErr, os.ErrNotExist) {
							t.Errorf("the missing file: %v, want that it does not exist", statErr)
						}
					}
					if target != "file" {
						return
					}
					assertOnlyFile(t, firstDir, "config.tar.gz")
					if err != nil {
						assertFile(t, first, []byte("old"), 0o644)
					} else {
						assertFile(t, first, configBundleBytes, 0o600)
					}
					if replaced == "before" && !errors.Is(err, errExportLink) {
						t.Errorf("error = %v, want %v", err, errExportLink)
					}
				})
			}
		}
	}
}

// TestConfigExportCreatesTheFileALinkNames covers a link to a file that does not
// exist: the export creates it, and it goes again if the export fails.
func TestConfigExportCreatesTheFileALinkNames(t *testing.T) {
	firstDir, secondDir := t.TempDir(), t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	path := chainOfLinks(t, 2, link)
	assertEmpty := func(dir string) {
		t.Helper()
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Errorf("directory holds %v (%v), want nothing", entries, err)
		}
	}
	if err := os.Symlink(filepath.Join(firstDir, "config.tar.gz"), link); err != nil {
		t.Fatalf("Symlink: %v", err)
	}

	if err := writeExport(path, io.MultiReader(strings.NewReader("new"), failingReader{})); err == nil {
		t.Error("a failed write returned no error")
	}
	assertEmpty(firstDir)

	if err := exportTo(t, path); err != nil {
		t.Fatalf("config export: %v", err)
	}
	created := filepath.Join(firstDir, "config.tar.gz")
	assertFile(t, created, configBundleBytes, 0o600)
	assertOnlyFile(t, firstDir, "config.tar.gz")

	// The link leads to another missing file by the time the kernel follows it.
	if err := os.Remove(created); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	onOpen(t, func() error {
		if err := os.Remove(link); err != nil {
			return err
		}
		return os.Symlink(filepath.Join(secondDir, "config.tar.gz"), link)
	}, func() {})
	if err := exportTo(t, path); !errors.Is(err, errExportLink) {
		t.Errorf("error = %v, want %v", err, errExportLink)
	}
	assertEmpty(firstDir)
	assertEmpty(secondDir)
}

// TestConfigExportKeepsAnEmptyFileItDidNotCreate switches a link to an existing
// empty file at each of the opens of an export to a missing file.
func TestConfigExportKeepsAnEmptyFileItDidNotCreate(t *testing.T) {
	for switchAt := 1; switchAt <= 2; switchAt++ {
		t.Run(fmt.Sprintf("open %d", switchAt), func(t *testing.T) {
			missingDir, emptyDir := t.TempDir(), t.TempDir()
			empty := filepath.Join(emptyDir, "config.tar.gz")
			if err := os.WriteFile(empty, nil, 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			if err := os.Chmod(empty, 0o644); err != nil {
				t.Fatalf("Chmod: %v", err)
			}
			link := filepath.Join(t.TempDir(), "link")
			if err := os.Symlink(filepath.Join(missingDir, "config.tar.gz"), link); err != nil {
				t.Fatalf("Symlink: %v", err)
			}
			opens := 0
			onOpen(t, func() error {
				if opens++; opens != switchAt {
					return nil
				}
				if err := os.Remove(link); err != nil {
					return err
				}
				return os.Symlink(empty, link)
			}, func() {})

			if err := exportTo(t, link); err == nil {
				t.Error("the export followed a link that changed")
			}
			if opens < switchAt {
				t.Fatalf("the path was opened %d times, want %d", opens, switchAt)
			}
			assertFile(t, empty, []byte{}, 0o644)
			if entries, err := os.ReadDir(missingDir); err != nil || len(entries) != 0 {
				t.Errorf("directory holds %v (%v), want nothing", entries, err)
			}
		})
	}
}

// TestConfigExportChecksTheLinkOfTheFileItCreates removes a link for the first
// open, so that the kernel finds no file, and then refuses to follow it.
func TestConfigExportChecksTheLinkOfTheFileItCreates(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Join(dir, "config.tar.gz"), link); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	answers := []error{syscall.ENOENT, syscall.EACCES}
	onOpen(t, func() error {
		answer := answers[0]
		answers = answers[1:]
		return answer
	}, func() {})
	if err := exportTo(t, link); !errors.Is(err, syscall.EACCES) {
		t.Errorf("error = %v, want %v", err, syscall.EACCES)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("directory holds %v (%v), want nothing", entries, err)
	}
}

// swappingReader is an export that runs swap once its first bytes are read.
type swappingReader struct {
	content io.Reader
	swap    func()
}

func (r *swappingReader) Read(b []byte) (int, error) {
	n, err := r.content.Read(b)
	if r.swap != nil {
		r.swap()
		r.swap = nil
	}
	return n, err
}

// putOther gives path to another file, as another writer would.
func putOther(t *testing.T, path string) {
	t.Helper()
	other := filepath.Join(t.TempDir(), "other")
	if err := os.WriteFile(other, []byte("other"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.Rename(other, path); err != nil {
		t.Fatalf("Rename: %v", err)
	}
}

// TestWriteExportKeepsAFileThatAppears puts another file at the output while
// the content is copied.
func TestWriteExportKeepsAFileThatAppears(t *testing.T) {
	for _, exists := range []bool{true, false} {
		t.Run(fmt.Sprintf("output exists %t", exists), func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.tar.gz")
			if exists {
				writeOldExport(t, path, 0o644)
			}
			err := writeExport(path, &swappingReader{
				content: bytes.NewReader(configBundleBytes),
				swap:    func() { putOther(t, path) },
			})
			if !errors.Is(err, errExportChanged) {
				t.Errorf("error = %v, want %v", err, errExportChanged)
			}
			assertFile(t, path, []byte("other"), 0o600)
			assertOnlyFile(t, dir, "config.tar.gz")
		})
	}
}

// onExchange answers for the exchange of two files until the test ends.
func onExchange(t *testing.T, exchange func(dir *os.Root, first, second string) error) {
	t.Helper()
	original := exchangeExport
	t.Cleanup(func() { exchangeExport = original })
	exchangeExport = exchange
}

// TestWriteExportPutsBackAFileThatAppearsLast puts another file at the output
// after the last check, just before the two files change places.
func TestWriteExportPutsBackAFileThatAppearsLast(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.tar.gz")
	writeOldExport(t, path, 0o644)
	probe, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatalf("OpenRoot: %v", err)
	}
	defer func() { _ = probe.Close() }()
	if err = exchangeFiles(probe, "config.tar.gz", "config.tar.gz"); errors.Is(err, errors.ErrUnsupported) {
		t.Skipf("no exchange of files here: %v", err)
	}

	appeared := false
	onExchange(t, func(root *os.Root, first, second string) error {
		if !appeared {
			appeared = true
			putOther(t, path)
		}
		return exchangeFiles(root, first, second)
	})
	err = writeExport(path, bytes.NewReader(configBundleBytes))
	if !errors.Is(err, errExportChanged) {
		t.Errorf("error = %v, want %v", err, errExportChanged)
	}
	assertFile(t, path, []byte("other"), 0o600)
	assertOnlyFile(t, dir, "config.tar.gz")
}

// TestWriteExportWithoutAnExchangeOfFiles covers a file system that cannot
// exchange two files: a file is replaced only where no other user can swap it.
func TestWriteExportWithoutAnExchangeOfFiles(t *testing.T) {
	onExchange(t, func(*os.Root, string, string) error { return errors.ErrUnsupported })
	for mode, want := range map[os.FileMode]error{
		0o700: nil, 0o755: nil, 0o775: errExportShared, 0o777 | os.ModeSticky: errExportShared,
	} {
		t.Run(mode.String(), func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.tar.gz")
			writeOldExport(t, path, 0o644)
			if err := os.Chmod(dir, mode); err != nil {
				t.Fatalf("Chmod: %v", err)
			}
			if err := writeExport(path, bytes.NewReader(configBundleBytes)); !errors.Is(err, want) {
				t.Errorf("error = %v, want %v", err, want)
			}
			if want == nil {
				assertFile(t, path, configBundleBytes, 0o600)
			} else {
				assertFile(t, path, []byte("old"), 0o644)
			}
			assertOnlyFile(t, dir, "config.tar.gz")
		})
	}
}

// TestConfigExportRefusesAChainTheKernelDoesNotFollow covers a chain with more
// links than the kernel follows in one lookup, counting those of directories.
func TestConfigExportRefusesAChainTheKernelDoesNotFollow(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "config.tar.gz")
	writeOldExport(t, file, 0o644)
	end := filepath.Join(chainOfLinks(t, 10, dir), "config.tar.gz")
	opens := 0
	onOpen(t, func() error { opens++; return nil }, func() {})
	if err := exportTo(t, chainOfLinks(t, maxExportLinks-5, end)); !errors.Is(err, syscall.ELOOP) {
		t.Errorf("error = %v, want ELOOP", err)
	}
	if opens != 1 {
		t.Errorf("the export opened %d paths, want only the given one", opens)
	}
	assertFile(t, file, []byte("old"), 0o644)
	assertOnlyFile(t, dir, "config.tar.gz")
}

// TestConfigExportRefusesAnExecutableLinkHoweverNamed covers the link to a
// replaced program behind a long chain and named from its own directory.
// It guards behavior the code before the support of long chains already had.
func TestConfigExportRefusesAnExecutableLinkHoweverNamed(t *testing.T) {
	dir := t.TempDir()
	program := filepath.Join(dir, "program")
	process := startProgram(t, program)
	if err := os.Remove(program); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	t.Chdir(process)
	for _, output := range []string{"exe", "./exe", chainOfLinks(t, maxExportLinks-1, process+"/exe")} {
		if err := exportTo(t, output); !errors.Is(err, errExportLink) {
			t.Errorf("%s: error = %v, want %v", output, err, errExportLink)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("directory holds %v, want nothing", entries)
	}
}

func TestIsDescriptorDir(t *testing.T) {
	if _, err := os.Stat("/proc/thread-self/fd"); err != nil {
		t.Skipf("no /proc here: %v", err)
	}
	for dir, want := range map[string]bool{
		"/dev/fd/":              true,
		"/proc/self/fd/":        true,
		"/proc/self/fd":         true,
		"/proc/thread-self/fd/": true,
		"/proc/self/":           false,
		"/proc/self/cwd/":       false,
		"/proc/self/fdinfo/":    false,
		"/dev/":                 false,
		"":                      false,
	} {
		if got := isDescriptorDir(dir); got != want {
			t.Errorf("isDescriptorDir(%q) = %t, want %t", dir, got, want)
		}
	}
}

// TestConfigExportRefusesAPathThatNamesADirectory covers paths that can only
// name a directory: the error is the one that opening the path gives.
func TestConfigExportRefusesAPathThatNamesADirectory(t *testing.T) {
	for _, output := range []string{
		"config.tar.gz/", "link/", "link-to-slash", "link-to-link", "missing/",
		"sub", "sub/", "sub/.", "sub/..", ".", "..", "link-to-sub",
	} {
		t.Run(output, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			writeOldExport(t, "config.tar.gz", 0o644)
			if err := os.Mkdir("sub", 0o700); err != nil {
				t.Fatalf("Mkdir: %v", err)
			}
			for link, target := range map[string]string{
				"link":          "config.tar.gz",
				"link-to-slash": "config.tar.gz/",
				"link-to-link":  "link-to-slash",
				"link-to-sub":   "sub",
			} {
				if err := os.Symlink(target, link); err != nil {
					t.Fatalf("Symlink: %v", err)
				}
			}
			before, err := os.ReadDir(dir)
			if err != nil {
				t.Fatalf("ReadDir: %v", err)
			}

			got := exportTo(t, output)
			assertFile(t, "config.tar.gz", []byte("old"), 0o644)
			after, err := os.ReadDir(dir)
			if err != nil {
				t.Fatalf("ReadDir: %v", err)
			}
			if len(after) != len(before) {
				t.Errorf("directory holds %v, want %v", after, before)
			}

			opened, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
			if err == nil {
				_ = opened.Close()
				t.Fatalf("%s can be opened as a file", output)
			}
			var want syscall.Errno
			if !errors.As(err, &want) || !errors.Is(got, want) {
				t.Errorf("error = %v, want %v", got, err)
			}
		})
	}
}

// TestConfigExportReplacesTheFileThePathNames covers relative paths, and ".."
// after a symbolic link, which leads to the parent of the link's target.
// It guards behavior the earlier code already had.
func TestConfigExportReplacesTheFileThePathNames(t *testing.T) {
	for _, output := range []string{
		"config.tar.gz", "./config.tar.gz", "sub/../config.tar.gz",
		"other/dir-link/../config.tar.gz", "other/file-link", "dangling",
	} {
		t.Run(output, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			for _, sub := range []string{"sub", "other"} {
				if err := os.Mkdir(sub, 0o700); err != nil {
					t.Fatalf("Mkdir: %v", err)
				}
			}
			for link, target := range map[string]string{
				"other/dir-link":  "../sub",
				"other/file-link": "dir-link/../config.tar.gz",
				"dangling":        "config.tar.gz",
			} {
				if err := os.Symlink(target, link); err != nil {
					t.Fatalf("Symlink: %v", err)
				}
			}
			if output != "dangling" {
				writeOldExport(t, "config.tar.gz", 0o644)
			}

			if err := exportTo(t, output); err != nil {
				t.Fatalf("config export: %v", err)
			}
			assertFile(t, filepath.Join(dir, "config.tar.gz"), configBundleBytes, 0o600)
			info, err := os.Lstat("config.tar.gz")
			if err != nil {
				t.Fatalf("Lstat: %v", err)
			}
			if !info.Mode().IsRegular() {
				t.Errorf("the export is a %v, want a regular file", info.Mode())
			}
		})
	}
}

// TestConfigExportRefusesAReadOnlyFile guards behavior the earlier code already
// had: replacing a file must not get around its mode.
func TestConfigExportRefusesAReadOnlyFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file modes")
	}
	path := filepath.Join(t.TempDir(), "config.tar.gz")
	writeOldExport(t, path, 0o400)

	if err := exportTo(t, path); !errors.Is(err, os.ErrPermission) {
		t.Errorf("error = %v, want permission denied", err)
	}
	assertFile(t, path, []byte("old"), 0o400)
}

func TestConfigExportReportsAServerFailure(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/config/export", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "storage unavailable", http.StatusInternalServerError)
	})

	env, _ := newFakeEnv(t, mux)
	if err := runCommand(t, newConfigCommand(env), "export"); err == nil {
		t.Fatal("config export returned no error for a 500")
	}
}

func TestWriterIsTerminalGuardsBinaryOutput(t *testing.T) {
	// A buffer is not a file, and a regular file is not a character device, so
	// piping and redirecting an export are both allowed.
	if writerIsTerminal(&bytes.Buffer{}) {
		t.Error("a buffer was treated as a terminal")
	}

	regular, err := os.CreateTemp(t.TempDir(), "export")
	if err != nil {
		t.Fatalf("CreateTemp: %v", err)
	}
	defer func() { _ = regular.Close() }()
	if writerIsTerminal(regular) {
		t.Error("a regular file was treated as a terminal")
	}

	// A character device is what the guard is looking for.
	devNull, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open %s: %v", os.DevNull, err)
	}
	defer func() { _ = devNull.Close() }()
	if !writerIsTerminal(devNull) {
		t.Errorf("%s is a character device and should trip the guard", os.DevNull)
	}

	if (&TerminalOutputError{}).Error() == "" {
		t.Error("the terminal guard's error has no message")
	}
}

func TestConfigImportIsADryRunByDefault(t *testing.T) {
	report := client.ImportReport{
		SchemaVersion: client.ConfigSchemaVersion,
		Changed:       true,
		Counts: client.ImportCounts{
			DevicesDeleted: 1, DevicesUpdated: 1, DevicesCreated: 1, MIBsImported: 1,
		},
		MIBs: []client.ConfigMIBChange{
			{Module: "IF-MIB", Action: client.MIBActionImport, File: "IF-MIB.txt"},
		},
		Devices: []client.ConfigChange{
			{Action: client.ConfigActionDelete, Name: "bastion", ID: 4, Detail: "192.0.2.14:161"},
			{
				Action: client.ConfigActionUpdate, Name: "core-01", ID: 1,
				Fields: []client.ConfigFieldChange{
					{Field: "address", From: "192.0.2.252", To: "192.0.2.253"},
					{Field: "mibs[IF-MIB].include_names", From: "[]", To: "[^ifIn]"},
				},
			},
			{Action: client.ConfigActionCreate, Name: "newswitch", Detail: "192.0.2.9:161"},
		},
	}

	var gotURI string
	var gotBody []byte
	mux := http.NewServeMux()
	mux.HandleFunc("/api/config/import", configImportHandler(t, report, &gotURI, &gotBody))

	path := writeTempFile(t, configBundleBytes)
	env, out := newFakeEnv(t, mux)
	if err := runCommand(t, newConfigCommand(env), "import", path); err != nil {
		t.Fatalf("config import: %v", err)
	}

	if gotURI != "/api/config/import" {
		t.Errorf("requested %q, want no apply parameter", gotURI)
	}
	if !bytes.Equal(gotBody, configBundleBytes) {
		t.Errorf("uploaded %q, want the file's bytes verbatim", gotBody)
	}

	got := out.String()
	for _, want := range []string{
		"DRY RUN", "nothing has been changed",
		"MIB modules", "import", "IF-MIB",
		"delete", "bastion", "(id 4)",
		"update", "core-01", "address: 192.0.2.252 -> 192.0.2.253",
		"mibs[IF-MIB].include_names: [] -> [^ifIn]",
		"create", "newswitch",
		"1 device deleted", "1 device updated", "1 device created", "1 MIB module imported",
		"--yes",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
}

func TestConfigImportAppliesWhenAsked(t *testing.T) {
	report := client.ImportReport{
		Applied:      true,
		Changed:      true,
		Counts:       client.ImportCounts{DevicesDeleted: 1},
		Devices:      []client.ConfigChange{{Action: client.ConfigActionDelete, Name: "bastion", ID: 4}},
		SafetyExport: "/app/data/webui/config-backups/pre-import-20260810T145103Z.tar.gz",
	}

	var gotURI string
	var gotBody []byte
	mux := http.NewServeMux()
	mux.HandleFunc("/api/config/import", configImportHandler(t, report, &gotURI, &gotBody))

	path := writeTempFile(t, configBundleBytes)
	env, out := newFakeEnv(t, mux)
	if err := runCommand(t, newConfigCommand(env), "import", path, "--yes"); err != nil {
		t.Fatalf("config import: %v", err)
	}

	if gotURI != "/api/config/import?apply=true" {
		t.Errorf("requested %q, want the apply parameter", gotURI)
	}

	got := out.String()
	if !strings.Contains(got, "APPLIED") {
		t.Errorf("output does not say the import was applied:\n%s", got)
	}
	if !strings.Contains(got, report.SafetyExport) {
		t.Errorf("output does not name the safety export:\n%s", got)
	}
	if strings.Contains(got, "--yes") {
		t.Errorf("an applied import still suggests --yes:\n%s", got)
	}
}

func TestConfigImportReportsANoOp(t *testing.T) {
	var gotURI string
	var gotBody []byte
	mux := http.NewServeMux()
	mux.HandleFunc("/api/config/import",
		configImportHandler(t, client.ImportReport{Changed: false}, &gotURI, &gotBody))

	path := writeTempFile(t, configBundleBytes)
	env, out := newFakeEnv(t, mux)
	if err := runCommand(t, newConfigCommand(env), "import", path); err != nil {
		t.Fatalf("config import: %v", err)
	}

	if !strings.Contains(out.String(), "already matches the file") {
		t.Errorf("output does not report a no-op:\n%s", out)
	}
}

func TestConfigImportEmitsTheReportAsJSON(t *testing.T) {
	want := client.ImportReport{
		Applied: true, Changed: true,
		Counts:       client.ImportCounts{DevicesDeleted: 2},
		SafetyExport: "/tmp/pre-import.tar.gz",
	}

	var gotURI string
	var gotBody []byte
	mux := http.NewServeMux()
	mux.HandleFunc("/api/config/import", configImportHandler(t, want, &gotURI, &gotBody))

	path := writeTempFile(t, configBundleBytes)
	env, out := newFakeEnv(t, mux)
	env.Opts.JSON = true
	if err := runCommand(t, newConfigCommand(env), "import", path, "--yes"); err != nil {
		t.Fatalf("config import: %v", err)
	}

	var got client.ImportReport
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("decode %q: %v", out.String(), err)
	}
	if got.SafetyExport != want.SafetyExport || got.Counts.DevicesDeleted != 2 {
		t.Errorf("report = %+v, want %+v", got, want)
	}
}

func TestConfigImportReadsStdin(t *testing.T) {
	var gotURI string
	var gotBody []byte
	mux := http.NewServeMux()
	mux.HandleFunc("/api/config/import",
		configImportHandler(t, client.ImportReport{}, &gotURI, &gotBody))

	env, _ := newFakeEnv(t, mux)
	env.In = bytes.NewReader(configBundleBytes)
	if err := runCommand(t, newConfigCommand(env), "import", "-"); err != nil {
		t.Fatalf("config import: %v", err)
	}

	if !bytes.Equal(gotBody, configBundleBytes) {
		t.Errorf("uploaded %q, want what was on stdin", gotBody)
	}
}

func TestConfigImportReportsAMissingFile(t *testing.T) {
	mux := http.NewServeMux()
	env, _ := newFakeEnv(t, mux)

	err := runCommand(t, newConfigCommand(env), "import",
		filepath.Join(t.TempDir(), "not-there.tar.gz"))

	var fileErr *ConfigFileError
	if !errors.As(err, &fileErr) {
		t.Fatalf("error = %v, want *ConfigFileError", err)
	}
	if fileErr.Op != "read" {
		t.Errorf("op = %q, want read", fileErr.Op)
	}
	if fileErr.Unwrap() == nil {
		t.Error("the file error does not carry its cause")
	}
}

func TestConfigImportSurfacesModulesThatMustBeImportedFirst(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/config/import", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"kind":            "missing_mibs",
			"message":         "2 MIB module(s) are not imported: ENTITY-MIB, IF-MIB",
			"missing_modules": []string{"ENTITY-MIB", "IF-MIB"},
		})
	})

	path := writeTempFile(t, configBundleBytes)
	env, _ := newFakeEnv(t, mux)
	err := runCommand(t, newConfigCommand(env), "import", path, "--yes")

	var configErr *client.ConfigDocumentError
	if !errors.As(err, &configErr) {
		t.Fatalf("error = %v, want *client.ConfigDocumentError", err)
	}
	if !configErr.MissingMIBs() {
		t.Error("the error does not report missing modules")
	}
	for _, module := range []string{"ENTITY-MIB", "IF-MIB"} {
		if !strings.Contains(err.Error(), module) {
			t.Errorf("message %q does not name %s", err, module)
		}
	}
}

func TestSummarizeCounts(t *testing.T) {
	tests := []struct {
		name   string
		counts client.ImportCounts
		want   string
	}{
		{"nothing at all", client.ImportCounts{}, "No changes."},
		{
			"one of each", client.ImportCounts{DevicesDeleted: 1, ProfilesCreated: 1},
			"1 device deleted, 1 profile created.",
		},
		{
			"several", client.ImportCounts{DevicesUpdated: 3, MIBsRefreshed: 17},
			"3 devices updated, 17 MIB modules refreshed.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := summarizeCounts(tt.counts); got != tt.want {
				t.Errorf("summarizeCounts() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBlankAndIDSuffixRenderEmptyValues(t *testing.T) {
	if got := blank(""); got != "(none)" {
		t.Errorf("blank(\"\") = %q", got)
	}
	if got := blank("x"); got != "x" {
		t.Errorf("blank(%q) = %q", "x", got)
	}
	if got := idSuffix(0); got != "" {
		t.Errorf("idSuffix(0) = %q, want nothing for a record that has no ID yet", got)
	}
	if got := idSuffix(7); got != " (id 7)" {
		t.Errorf("idSuffix(7) = %q", got)
	}
}

func TestConfigCommandsAreReachableFromTheRoot(t *testing.T) {
	root := NewRootCommand("test", "abc", "today")

	config, _, err := root.Find([]string{"config"})
	if err != nil {
		t.Fatalf("config is not registered: %v", err)
	}
	for _, name := range []string{"export", "import"} {
		if _, _, findErr := root.Find([]string{"config", name}); findErr != nil {
			t.Errorf("config %s is not registered: %v", name, findErr)
		}
	}
	if config.Short == "" {
		t.Error("the config command has no summary")
	}
}

// writeTempFile puts content in a file for a command to read.
func writeTempFile(t *testing.T, content []byte) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.tar.gz")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	return path
}

func TestConfigTimeoutHonoursAnExplicitTimeout(t *testing.T) {
	root := NewRootCommand("test", "abc", "today")
	opts := &Options{Timeout: 3 * time.Second}

	config, _, err := root.Find([]string{"config"})
	if err != nil {
		t.Fatalf("find config: %v", err)
	}

	// Untouched, a configuration command gets the long default: an import
	// re-parses every MIB module a bundle carries.
	if got := configTimeout(config, opts); got != ConfigCommandTimeout {
		t.Errorf("configTimeout() = %s, want %s", got, ConfigCommandTimeout)
	}

	if err := root.PersistentFlags().Set("timeout", "3s"); err != nil {
		t.Fatalf("set --timeout: %v", err)
	}
	if got := configTimeout(config, opts); got != 3*time.Second {
		t.Errorf("configTimeout() = %s, want the operator's 3s", got)
	}
}

func TestConfigTimeoutWithoutARootTimeoutFlag(t *testing.T) {
	// A command tree built without the root's persistent flags — which is how
	// the subcommand tests run it — still gets a usable deadline.
	env, _ := newFakeEnv(t, http.NewServeMux())
	cmd := newConfigCommand(env)
	if got := configTimeout(cmd, env.Opts); got != ConfigCommandTimeout {
		t.Errorf("configTimeout() = %s, want %s", got, ConfigCommandTimeout)
	}
}

func TestConfigImportReportsAStdinFailure(t *testing.T) {
	env, _ := newFakeEnv(t, http.NewServeMux())
	env.In = failingReader{}

	err := runCommand(t, newConfigCommand(env), "import", "-")

	var fileErr *ConfigFileError
	if !errors.As(err, &fileErr) {
		t.Fatalf("error = %v, want *ConfigFileError", err)
	}
	if fileErr.Path != "stdin" {
		t.Errorf("path = %q, want stdin", fileErr.Path)
	}
}

func TestRenderImportReportOmitsSectionsWithNothingInThem(t *testing.T) {
	var out bytes.Buffer
	renderImportReport(&out, &client.ImportReport{
		Changed: true,
		Counts:  client.ImportCounts{ProfilesCreated: 1},
		Profiles: []client.ConfigChange{
			{Action: client.ConfigActionCreate, Name: "core", Detail: "2 MIB(s)"},
		},
	})

	got := out.String()
	if strings.Contains(got, "MIB modules") {
		t.Errorf("a report with no MIB changes printed a MIB section:\n%s", got)
	}
	if strings.Contains(got, "Devices") {
		t.Errorf("a report with no device changes printed a device section:\n%s", got)
	}
	if !strings.Contains(got, "core") || !strings.Contains(got, "2 MIB(s)") {
		t.Errorf("the profile change is missing:\n%s", got)
	}
}

// failingReader stands in for a stdin that cannot be read.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) {
	return 0, errors.New("stdin is closed")
}
