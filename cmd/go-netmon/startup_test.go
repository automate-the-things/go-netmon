package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/config"
)

// mainHelperEnv makes TestMainHelper run main in a process of its own.
const mainHelperEnv = "GO_NETMON_TEST_MAIN"

// TestMainHelper is not a test: it is main, with a stamped version, for the
// test below.
func TestMainHelper(t *testing.T) {
	if os.Getenv(mainHelperEnv) == "" {
		t.Skip("runs only as a child process")
	}
	version, gitCommit, buildDate = "v9.8.7", "abc1234", "2026-01-02"
	main()
}

// TestABadLoggingSettingStopsThePoller starts the process on a file that is
// valid but for one logging setting. It has to exit with an error that names
// the setting, after reporting the version it was built from.
func TestABadLoggingSettingStopsThePoller(t *testing.T) {
	tests := []struct {
		key     string
		section string
	}{
		{"logging.level", "logging:\n  level: trace\n"},
		{"logging.format", "logging:\n  format: xml\n"},
		{"logging.output", "logging:\n  output: syslog\n"},
		{"logging.file", "logging:\n  output: file\n"},
	}

	const base = "prometheus:\n  remote_write_url: \"http://127.0.0.1:1/api/v1/write\"\n"

	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.yaml")

			// Without the logging section the same file loads, so the section
			// is what stops the process.
			if err := os.WriteFile(path, []byte(base), 0o600); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			if _, err := config.LoadFromFileWithOverrides(path, config.Overrides{}); err != nil {
				t.Fatalf("the base configuration does not load: %v", err)
			}
			if err := os.WriteFile(path, []byte(base+tt.section), 0o600); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}

			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMainHelper$")
			cmd.Env = append(os.Environ(), mainHelperEnv+"=1", config.ConfigPathEnvVar+"="+path)
			cmd.Dir = dir

			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 {
				t.Fatalf("the poller ended with %v, want exit status 1 (output %q)", err, out)
			}
			for _, want := range []string{
				"Failed to load configuration",
				tt.key,
				"go-netmon v9.8.7 (commit abc1234, built 2026-01-02)",
			} {
				if !strings.Contains(string(out), want) {
					t.Errorf("output = %q, want it to contain %q", out, want)
				}
			}
		})
	}
}

func TestVersionBannerUnstampedDefaults(t *testing.T) {
	want := "go-netmon dev (commit unknown, built unknown) - SNMP Monitoring Service"
	if got := versionBanner(); got != want {
		t.Errorf("versionBanner() = %q, want %q", got, want)
	}
}
