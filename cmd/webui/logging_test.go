package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jeremyhahn/go-netmon/internal/config"
)

// webuiProcess is what a web UI run as a process of its own wrote.
type webuiProcess struct {
	stdout, stderr string
	logFile        string
}

// serveOnce runs the web UI as a process of its own until it serves, asks for
// one page and ends it as a service manager does.
func serveOnce(t *testing.T, level, logFile string) webuiProcess {
	t.Helper()
	return serveProcess(t, "TestMainHelper", http.NotFoundHandler(), level, logFile, func(address string) {
		resp, err := http.Get("http://" + address + "/")
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})
}

// serveProcess runs the web UI as a process of its own, through the test
// function helper, calls use once it serves and then ends it as a service
// manager does. The handler stands in for Prometheus and the poller. One MIB
// module it is told to load does not exist, so it has a failure to report.
func serveProcess(t *testing.T, helper string, handler http.Handler, level, logFile string,
	use func(address string),
) webuiProcess {
	t.Helper()
	upstream := httptest.NewServer(handler)
	defer upstream.Close()
	systemd := newManager(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(validConfig+fmt.Sprintf(`
mib:
  auto_load: [NO-SUCH-MIB]
webui:
  stream_interval: 1
logging:
  level: %s
  format: json
  output: file
  file: %q
`, level, logFile)), 0o600))

	ctx, cancel := context.WithTimeout(context.Background(), 2*runDeadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+helper+"$",
		"-listen=127.0.0.1:0", "-prometheus="+upstream.URL, "-poller="+upstream.URL,
		"-db="+filepath.Join(dir, "webui"), "-mib-storage="+filepath.Join(dir, "mibs"),
		"-mib-catalog="+filepath.Join(dir, "mib.db"))
	cmd.Env = append(os.Environ(), mainHelperEnv+"=1", config.ConfigPathEnvVar+"="+path,
		"NOTIFY_SOCKET="+systemd.conn.LocalAddr().String())
	cmd.Dir = dir
	var stdout, stderr syncBuffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	require.NoError(t, cmd.Start())
	defer func() { _ = cmd.Process.Kill() }()

	use(systemd.servingAddress(t))

	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	require.NoError(t, cmd.Wait(), "stderr: %s", &stderr)

	logged, err := os.ReadFile(logFile)
	if err != nil {
		require.ErrorIs(t, err, os.ErrNotExist)
	}
	return webuiProcess{stdout: stdout.String(), stderr: stderr.String(), logFile: string(logged)}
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
		if assert.NoError(t, json.Unmarshal([]byte(line), &record), "not a JSON log record: %q", line) {
			assert.NotEmpty(t, record.Msg, "a record without a message: %q", line)
			records = append(records, record)
		}
	}
	return records
}

// TestTheWebUILogsEveryLineAsJSON runs the process from start to shutdown:
// once the settings are read, each line is a JSON record in the log file.
func TestTheWebUILogsEveryLineAsJSON(t *testing.T) {
	out := serveOnce(t, "debug", filepath.Join(t.TempDir(), "webui.log"))

	records := parseLog(t, out.logFile)
	require.NotEmpty(t, records, "the log file is empty")
	assert.Equal(t, "Shutdown complete", records[len(records)-1].Msg)

	// The banner and the three store paths come before the configuration.
	assert.Equal(t, 4, strings.Count(out.stderr, "\n"), "stderr: %s", out.stderr)
	assert.Contains(t, out.stderr, "go-netmon Web UI v9.8.7")
}

// TestTheWebUIAtLevelWarnLogsOnlyFailures checks the level setting: progress is
// dropped, a failure is not.
func TestTheWebUIAtLevelWarnLogsOnlyFailures(t *testing.T) {
	out := serveOnce(t, "warn", filepath.Join(t.TempDir(), "webui.log"))

	failed := false
	for _, record := range parseLog(t, out.logFile) {
		assert.Contains(t, []string{"WARN", "ERROR"}, record.Level, "message: %s", record.Msg)
		failed = failed || record.Msg == "Failed to load MIB module"
	}
	assert.True(t, failed, "level warn dropped the failure: %s", out.logFile)
}

// TestTheWebUIServesWithoutItsLogFile gives the web UI a log file it cannot
// open: it says so and serves with the default logging settings.
func TestTheWebUIServesWithoutItsLogFile(t *testing.T) {
	out := serveOnce(t, "error", filepath.Join(t.TempDir(), "missing", "webui.log"))

	assert.Contains(t, out.stderr, "Warning: failed to initialize logging, using the default logging settings")
	assert.Contains(t, out.stdout, `"level":"INFO","msg":"Listening`, "the default settings are not in use")
	assert.Empty(t, out.logFile)
}
