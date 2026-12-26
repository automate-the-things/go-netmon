package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/jeremyhahn/go-netmon/internal/config"
)

// badLoggingSettings are the settings the configuration refuses, by the key
// the error has to name.
var badLoggingSettings = map[string]string{
	"logging.level":  "logging:\n  level: trace\n",
	"logging.format": "logging:\n  format: xml\n",
	"logging.output": "logging:\n  output: syslog\n",
	"logging.file":   "logging:\n  output: file\n",
}

func TestLoadConfigWarnsAndUsesTheDefaultsOnABadLoggingSetting(t *testing.T) {
	for key, section := range badLoggingSettings {
		t.Run(key, func(t *testing.T) {
			logs := captureLog(t)
			// The file also sets a value of its own, which must not survive.
			writeConfig(t, validConfig+"webui:\n  stream_interval: 42\n"+section)
			t.Setenv("NETMON_WEBUI_LISTEN_ADDRESS", "127.0.0.1:7777")

			cfg, err := loadConfig(addressOverrides())
			require.NoError(t, err)

			assert.Contains(t, logs.String(), "Warning: failed to load config, using defaults")
			assert.Contains(t, logs.String(), key, "the warning does not name the setting")
			assert.Equal(t, config.LoggingConfig{Level: "info", Format: "json", Output: "stdout"}, cfg.Logging)
			assert.Equal(t, 5, cfg.WebUI.StreamInterval, "the rest of the file was used")
			assert.Equal(t, "127.0.0.1:7777", cfg.WebUI.ListenAddress, "the environment was dropped")
		})
	}
}

func TestLoadConfigUsesAFileThatLoads(t *testing.T) {
	logs := captureLog(t)
	writeConfig(t, validConfig+"logging:\n  level: debug\n  format: text\n")

	cfg, err := loadConfig(addressOverrides())
	require.NoError(t, err)
	assert.Equal(t, config.LoggingConfig{Level: "debug", Format: "text", Output: "stdout"}, cfg.Logging)
	assert.NotContains(t, logs.String(), "Warning")
}

// TestRunServesWithABadLoggingSetting takes the fallback through a whole start.
func TestRunServesWithABadLoggingSetting(t *testing.T) {
	logs := captureLog(t)
	upstream := httptest.NewServer(http.NotFoundHandler())
	defer upstream.Close()

	writeConfig(t, validConfig+badLoggingSettings["logging.level"])
	useAddresses(t, "127.0.0.1:0", upstream.URL)
	useTempStores(t)
	systemd := newManager(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx, systemd.notifier, time.Now()) }()
	systemd.servingAddress(t)
	cancel()
	require.NoError(t, waitForRun(t, done))

	assert.Contains(t, logs.String(), "Warning: failed to load config, using defaults")
	assert.Contains(t, logs.String(), "Logging initialized (level: info, format: json, output: stdout)")
}

// mainHelperEnv makes TestMainHelper run main in a process of its own.
const mainHelperEnv = "GO_NETMON_WEBUI_TEST_MAIN"

// TestMainHelper is not a test: it is main, with a stamped version, for the
// test below.
func TestMainHelper(t *testing.T) {
	if os.Getenv(mainHelperEnv) == "" {
		t.Skip("runs only as a child process")
	}
	version, gitCommit, buildDate = "v9.8.7", "abc1234", "2026-01-02"
	main()
}

func TestTheProcessReportsItsVersion(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), runDeadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMainHelper$")
	// An unusable notification socket ends the process right after the banner,
	// before it opens a store or an address.
	cmd.Env = append(os.Environ(), mainHelperEnv+"=1", "NOTIFY_SOCKET=unusable")
	cmd.Dir = t.TempDir()

	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit, "output: %s", out)
	assert.Contains(t, string(out), "go-netmon Web UI v9.8.7 (commit abc1234, built 2026-01-02)")
}

func TestVersionBannerUnstampedDefaults(t *testing.T) {
	assert.Equal(t, "go-netmon Web UI dev (commit unknown, built unknown)", versionBanner())
}
