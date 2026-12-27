package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/testsupport"
)

// processDeadline bounds every wait on the process under test.
const processDeadline = 60 * time.Second

// pollerProcess is the poller running as a process of its own, with a log file.
type pollerProcess struct {
	cmd     *exec.Cmd
	stderr  *syncBuffer
	logFile string
}

// logged returns what the log file holds.
func (p *pollerProcess) logged(t *testing.T) string {
	t.Helper()
	content, err := os.ReadFile(p.logFile)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read the log file: %v", err)
	}
	return string(content)
}

// startPoller starts the poller with one device nothing answers for and one
// MIB module that does not exist, so that it has failures to report.
func startPoller(t *testing.T, level, logFile string) *pollerProcess {
	t.Helper()
	dir := t.TempDir()
	access := testsupport.PollableAccess()
	content := fmt.Sprintf(`
prometheus:
  remote_write_url: "http://127.0.0.1:1/api/v1/write"
global:
  snmp_timeout: 1
mib:
  storage_path: %q
  auto_load: [NO-SUCH-MIB]
devices:
  - name: bastion
    address: "127.0.0.1:1"
    snmp_version: %q
    community: %q
    username: %q
    auth_protocol: %q
    auth_password: %q
    priv_protocol: %q
    priv_password: %q
    enabled: true
logging:
  level: %s
  format: json
  output: file
  file: %q
`, filepath.Join(dir, "mib.db"), access.SNMPVersion, access.Community, access.Username,
		access.AuthProtocol, access.AuthPassword, access.PrivProtocol, access.PrivPassword, level, logFile)
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*processDeadline)
	t.Cleanup(cancel)
	p := &pollerProcess{stderr: &syncBuffer{}, logFile: logFile}
	p.cmd = exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMainHelper$")
	p.cmd.Env = append(os.Environ(), mainHelperEnv+"=1", config.ConfigPathEnvVar+"="+path,
		"NETMON_API_LISTEN_ADDRESS=127.0.0.1:0", "NETMON_METRICS_LISTEN_ADDRESS=127.0.0.1:0",
		"MIB_UPLOADED_PATH="+dir, "WEBUI_URL=")
	p.cmd.Dir = dir
	p.cmd.Stderr = p.stderr
	if err := p.cmd.Start(); err != nil {
		t.Fatalf("start the poller: %v", err)
	}
	t.Cleanup(func() { _ = p.cmd.Process.Kill() })
	return p
}

// stopAfterAPoll ends the process as a service manager does, once it has
// reported a poll that failed.
func (p *pollerProcess) stopAfterAPoll(t *testing.T) {
	t.Helper()
	const failure = "Poll error"
	deadline := time.Now().Add(processDeadline)
	for !strings.Contains(p.logged(t), failure) && !strings.Contains(p.stderr.String(), failure) {
		if time.Now().After(deadline) {
			t.Fatalf("no failed poll was reported; log file:\n%s\nstderr:\n%s", p.logged(t), p.stderr)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("signal the poller: %v", err)
	}
	if err := p.cmd.Wait(); err != nil {
		t.Fatalf("the poller ended with %v; stderr:\n%s", err, p.stderr)
	}
}

// logRecord is the part of a JSON log line the tests read.
type logRecord struct {
	Level string `json:"level"`
	Msg   string `json:"msg"`
}

// parseLog fails the test for a line that is not a JSON record.
func parseLog(t *testing.T, content string) []logRecord {
	t.Helper()
	var records []logRecord
	for line := range strings.Lines(content) {
		var record logRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil || record.Msg == "" {
			t.Errorf("not a JSON log record: %q (%v)", line, err)
			continue
		}
		records = append(records, record)
	}
	return records
}

// TestThePollerLogsEveryLineAsJSON runs the process from start to shutdown:
// once the settings are read, each line is a JSON record in the log file.
func TestThePollerLogsEveryLineAsJSON(t *testing.T) {
	p := startPoller(t, "debug", filepath.Join(t.TempDir(), "netmon.log"))
	p.stopAfterAPoll(t)

	content := p.logged(t)
	records := parseLog(t, content)
	if len(records) == 0 {
		t.Fatal("the log file is empty")
	}
	if last := records[len(records)-1].Msg; last != "Shutdown complete" {
		t.Errorf("the last line is %q, want the end of the shutdown", last)
	}

	// Only the banner is written before the configuration is read.
	if stderr := strings.TrimSpace(p.stderr.String()); strings.Contains(stderr, "\n") ||
		!strings.Contains(stderr, "go-netmon v9.8.7") {
		t.Errorf("stderr = %q, want only the version banner", stderr)
	}

	access := testsupport.PollableAccess()
	for _, secret := range []string{access.Community, access.AuthPassword, access.PrivPassword} {
		if secret != "" && strings.Contains(content, secret) {
			t.Error("the log file holds a device credential")
		}
	}
}

// TestThePollerAtLevelWarnLogsOnlyFailures checks the level setting: progress
// is dropped, a failure is not.
func TestThePollerAtLevelWarnLogsOnlyFailures(t *testing.T) {
	p := startPoller(t, "warn", filepath.Join(t.TempDir(), "netmon.log"))
	p.stopAfterAPoll(t)

	seen := map[string]bool{}
	for _, record := range parseLog(t, p.logged(t)) {
		if record.Level != "WARN" && record.Level != "ERROR" {
			t.Errorf("level warn wrote a line at %s: %q", record.Level, record.Msg)
		}
		seen[record.Msg] = true
	}
	for _, want := range []string{"Failed to load MIB module", "Poll error"} {
		if !seen[want] {
			t.Errorf("level warn dropped the failure %q", want)
		}
	}
}

// TestAnUnusableLogFileStopsThePoller keeps the poller from running without
// the log its operator asked for.
func TestAnUnusableLogFileStopsThePoller(t *testing.T) {
	p := startPoller(t, "info", filepath.Join(t.TempDir(), "missing", "netmon.log"))

	err := p.cmd.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("the poller ended with %v, want exit status 1", err)
	}
	if !strings.Contains(p.stderr.String(), "failed to initialize logging") {
		t.Errorf("stderr = %q, want the reason", p.stderr)
	}
}
