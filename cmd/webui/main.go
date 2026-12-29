// Command webui serves the go-netmon management API and web interface.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/logging"
	"github.com/jeremyhahn/go-netmon/internal/mib"
	"github.com/jeremyhahn/go-netmon/internal/mib/loader"
	"github.com/jeremyhahn/go-netmon/internal/sdnotify"
	"github.com/jeremyhahn/go-netmon/internal/webui"
	"github.com/jeremyhahn/go-netmon/internal/webui/alarm"
	"github.com/jeremyhahn/go-netmon/internal/webui/api"
	"github.com/jeremyhahn/go-netmon/internal/webui/client"
	"github.com/jeremyhahn/go-netmon/internal/webui/provider"
	ws "github.com/jeremyhahn/go-netmon/internal/webui/websocket"
)

// Build metadata, set via -ldflags at build time (the Makefile's
// VERSION_LDFLAGS).
var (
	version   = "dev"
	gitCommit = "unknown"
	buildDate = "unknown"
)

var (
	// The three address flags carry no default of their own: the default lives
	// in the config package's defaults layer, and a flag left unset must not
	// mask the environment (NETMON_WEBUI_*) or the config file.
	_              = flag.String("listen", "", "Web UI listen address (config webui.listen_address, env NETMON_WEBUI_LISTEN_ADDRESS)")
	_              = flag.String("prometheus", "", "Prometheus URL for querying metrics (config webui.prometheus_url, env NETMON_WEBUI_PROMETHEUS_URL)")
	_              = flag.String("poller", "", "Poller service URL for device management (config webui.poller_url, env NETMON_WEBUI_POLLER_URL)")
	dbPath         = flag.String("db", "data/webui", "Database path for Web UI storage (PebbleDB directory)")
	mibStoragePath = flag.String("mib-storage", "data/mibs", "Path to store uploaded MIB files")

	// mibCatalogPath is the web UI's own parsed MIB catalog, separate from -db and from the poller's catalog.
	mibCatalogPath = flag.String("mib-catalog", "data/mib.db",
		"Path to the parsed MIB catalog (PebbleDB directory)")
)

// versionBanner is the first line the web UI logs: the version it was built from.
func versionBanner() string {
	return fmt.Sprintf("go-netmon Web UI %s (commit %s, built %s)", version, gitCommit, buildDate)
}

func main() {
	flag.Parse()

	log.Print(versionBanner())
	log.Printf("Database path: %s", *dbPath)
	log.Printf("MIB storage: %s", *mibStoragePath)
	log.Printf("MIB catalog: %s", *mibCatalogPath)

	cfg, err := loadConfig(addressOverrides())
	if err != nil {
		log.Fatalf("Application error: %v", err)
	}
	logger, logCloser, err := openLogging(&cfg.Logging)
	if err != nil {
		log.Fatalf("Application error: %v", err)
	}

	err = runUntilSignal(cfg, logger)
	if err != nil {
		slog.Error("Application error", "error", err)
	} else {
		slog.Info("Shutdown complete")
	}

	// Closed last: everything above still writes to it.
	if closeErr := logCloser.Close(); closeErr != nil {
		fmt.Fprintf(os.Stderr, "Error closing log file: %v\n", closeErr)
	}
	if err != nil {
		os.Exit(1)
	}
}

// openLogging makes the configured logger the process default. When it cannot
// be built, because the log file does not open, that is a warning: cfg becomes
// the default logging settings and the web UI runs with those.
func openLogging(cfg *config.LoggingConfig) (*slog.Logger, io.Closer, error) {
	logger, closer, err := logging.New(*cfg)
	if err != nil {
		log.Printf("Warning: failed to initialize logging, using the default logging settings: %v", err)
		var defaults config.Config
		config.ApplyDefaults(&defaults)
		*cfg = defaults.Logging
		if logger, closer, err = logging.New(*cfg); err != nil {
			return nil, nil, fmt.Errorf("failed to initialize logging: %w", err)
		}
	}
	logging.SetDefault(logger)
	slog.Info("Logging initialized",
		"log_level", cfg.Level, "log_format", cfg.Format, "log_output", cfg.Output)
	return logger, closer, nil
}

// addressOverrides is the flag layer for the bind and target addresses: only
// the flags the operator actually set, so an unset flag never masks the
// environment or the config file.
func addressOverrides() config.Overrides {
	return config.FlagOverrides(flag.CommandLine, map[string]string{
		"listen":     config.KeyWebUIListen,
		"prometheus": config.KeyWebUIPrometheus,
		"poller":     config.KeyWebUIPoller,
	})
}

// runUntilSignal owns the cancellable context so that main can exit through
// os.Exit without stranding a deferred cancel.
func runUntilSignal(cfg *config.Config, logger *slog.Logger) error {
	// Start time, so the startup-complete log line can state how long the service was unavailable.
	started := time.Now()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// The service manager, if there is one. A process started any other way
	// gets a notifier that discards what it is told, so nothing below has to
	// ask whether it is running under systemd.
	notifier, err := sdnotify.New()
	if err != nil {
		return fmt.Errorf("failed to open the systemd notification socket: %w", err)
	}
	defer func() {
		if closeErr := notifier.Close(); closeErr != nil {
			slog.ErrorContext(ctx, "Error closing the notification socket", "error", closeErr)
		}
	}()
	if notifier.Supervised() {
		slog.InfoContext(ctx, "Supervised by systemd; readiness will be reported once the listener is bound")
	}

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	go func() {
		sig := <-sigChan
		slog.InfoContext(ctx, "Received shutdown signal", "signal", sig.String())
		slog.InfoContext(ctx, "Initiating graceful shutdown...")
		// Tell the manager the service is on its way down before the shutdown
		// starts, so a slow drain reads as deactivating rather than as a
		// service that has silently stopped answering.
		if notifyErr := notifier.Stopping(); notifyErr != nil {
			slog.WarnContext(ctx, "Failed to report shutdown to systemd", "error", notifyErr)
		}
		cancel()
	}()

	return run(ctx, cfg, logger, notifier, started)
}

// loadConfig loads the configuration file. A file that does not load, a bad
// logging setting included, is a warning: the web UI runs with the defaults
// and with none of the file.
func loadConfig(overrides config.Overrides) (*config.Config, error) {
	cfg, err := config.LoadWithOverrides(overrides)
	if err == nil {
		return cfg, nil
	}
	log.Printf("Warning: failed to load config, using defaults: %v", err)
	cfg = &config.Config{
		MIB: config.MIBConfig{
			AutoLoad: []string{"SNMPv2-MIB", "IF-MIB", "CISCO-BGP4-MIB"},
		},
	}
	// Fills every section the literal above leaves empty, logging included.
	config.ApplyDefaults(cfg)
	// The addresses still honor the environment and flags without a
	// usable file. A file that cannot be parsed is skipped here.
	if err := config.ResolveAddresses(cfg, "", overrides); err != nil {
		return nil, err
	}
	return cfg, nil
}

func run(ctx context.Context, cfg *config.Config, logger *slog.Logger, notifier *sdnotify.Notifier, started time.Time) error {
	slog.InfoContext(ctx, "Listen address", "address", cfg.WebUI.ListenAddress)
	slog.InfoContext(ctx, "Prometheus URL", "url", cfg.WebUI.PrometheusURL)
	slog.InfoContext(ctx, "Poller URL", "url", cfg.WebUI.PollerURL)

	configureMIB(&cfg.MIB, *mibCatalogPath, *mibStoragePath)
	slog.InfoContext(ctx, "MIB search paths", "paths", cfg.MIB.Paths)

	// Initialize MIB loader
	slog.InfoContext(ctx, "Initializing MIB loader...")
	status(notifier, "opening the MIB catalog")
	mibLoader, err := loader.New(&cfg.MIB)
	if err != nil {
		return fmt.Errorf("failed to initialize MIB loader: %w", err)
	}
	defer func() {
		slog.InfoContext(ctx, "Closing MIB loader...")
		if closeErr := mibLoader.Close(); closeErr != nil {
			slog.ErrorContext(ctx, "Error closing MIB loader", "error", closeErr)
		}
	}()

	// Load MIB modules
	slog.InfoContext(ctx, "Loading MIB modules...")
	mibLoader.SetProgress(mibProgress(notifier, "auto-loading MIB modules"))
	if loadErr := mibLoader.Load(); loadErr != nil {
		return fmt.Errorf("failed to load MIBs: %w", loadErr)
	}
	slog.InfoContext(ctx, "MIB modules loaded successfully")

	// Get MIB storage
	mibStorage := mibLoader.GetStorage()
	if mibStorage == nil {
		return errors.New("MIB loader returned no usable storage")
	}

	// Create MIB provider
	mibProvider := provider.NewMIBProvider(mibLoader, mibStorage)

	// Create Prometheus client
	promClient := api.NewPrometheusClient(cfg.WebUI.PrometheusURL)

	// Initialize poller client. Its per-request timeout is one link in the
	// budget documented in internal/webui/api/timeouts.go.
	slog.InfoContext(ctx, "Initializing poller client...", "url", cfg.WebUI.PollerURL)
	pollerClient := client.NewPollerClient(cfg.WebUI.PollerURL, api.PollerRequestTimeout)
	slog.InfoContext(ctx, "Poller client initialized")

	// Resolve the embedded assets here so a broken embed fails at startup.
	staticAssets, err := webui.Static()
	if err != nil {
		return fmt.Errorf("failed to open embedded web UI assets: %w", err)
	}

	// Create API server
	slog.InfoContext(ctx, "Initializing Web UI server...")
	server, err := api.NewServer(api.Config{
		QueryFunc: func(ctx context.Context, query string) ([]ws.MetricValue, error) {
			return promClient.Query(ctx, query)
		},
		MIBProvider:     mibProvider,
		MIBLoader:       mibLoader,
		DBPath:          *dbPath,
		MIBStoragePath:  *mibStoragePath,
		PollerClient:    pollerClient,
		PromClient:      promClient,
		GoNetmonBaseURL: cfg.WebUI.PollerURL, // Pass poller URL for OID learner proxy
		Assets:          staticAssets,
		Logger:          logger,

		// What the unit's status line says through the longest stretch of a
		// cold start.
		StartupProgress: mibProgress(notifier, "loading imported MIB modules"),

		// The poller's global timing. The web UI does not poll, but it has to
		// report the interval a device that inherits the default is polled at,
		// and it has to know the SNMP budget an interval can undercut.
		Polling: api.PollingConfig{
			DefaultInterval: cfg.Global.DefaultPollInterval,
			SNMPTimeout:     cfg.Global.SNMPTimeout,
			SNMPRetries:     cfg.Global.SNMPRetries,
		},

		// How often every connected browser is pushed a round of updates.
		StreamInterval: time.Duration(cfg.WebUI.StreamInterval) * time.Second,

		// Alarm rules come from the poller's config file; SIGHUP re-reads them without a restart.
		AlarmRules: alarm.RulesFrom(cfg.Alarms),
	})
	if err != nil {
		return fmt.Errorf("failed to create server: %w", err)
	}
	defer func() {
		slog.InfoContext(ctx, "Closing server...")
		if err := server.Close(); err != nil {
			slog.ErrorContext(ctx, "Error closing server", "error", err)
		}
	}()

	// The background loops end before the store and the log file they use close.
	loopCtx, stopLoops := context.WithCancel(ctx)
	var loops sync.WaitGroup
	defer func() {
		stopLoops()
		loops.Wait()
	}()

	// Load stored MIBs from database into MIB storage
	slog.InfoContext(ctx, "Loading stored MIBs from database...")
	status(notifier, "loading imported MIB modules")
	if err := server.LoadStoredMIBs(ctx); err != nil {
		slog.WarnContext(ctx, "Failed to load stored MIBs", "error", err)
	}

	// Load existing devices and register them with the poller
	slog.InfoContext(ctx, "Loading existing devices from database...")
	if err := server.LoadAndRegisterDevices(ctx); err != nil {
		slog.WarnContext(ctx, "Failed to load and register devices", "error", err)
	}

	// Keep the metric catalog warm. A dashboard load reads what is held
	// rather than four Prometheus queries and 26,000 rows of JSON.
	loops.Go(func() { server.RunCatalogRefresh(loopCtx) })

	// Evaluate the alarm rules for as long as the server runs.
	if evaluator := server.Alarms(); evaluator != nil {
		slog.InfoContext(ctx, "Watching alarm rules", "rules", evaluator.RuleCount())
		loops.Go(func() { evaluator.Run(loopCtx) })
	}

	loops.Go(func() { reloadOnSignal(loopCtx, server) })

	// Bind before announcing readiness: the MIB catalog load before this point can take minutes.
	status(notifier, "binding "+cfg.WebUI.ListenAddress)
	// listenErr rather than err: the outer err is still live here, and
	// shadowing it would hide a failure to bind behind a name that already
	// means something else in this function.
	listener, listenErr := server.Listen(ctx, cfg.WebUI.ListenAddress)
	if listenErr != nil {
		return listenErr
	}

	// The line to grep for, and the one that was missing. Everything before it
	// happened with nothing listening, so the elapsed time it reports is how
	// long the dashboard was down for this restart.
	slog.InfoContext(ctx, "Listening — the web UI is ready to serve; it served nothing during startup",
		"address", listener.Addr().String(), "startup", time.Since(started).Truncate(time.Millisecond).String())
	slog.InfoContext(ctx, "Open the web UI in your browser", "url", "http://localhost"+cfg.WebUI.ListenAddress)

	// Send READY=1 only once the listener is bound.
	if notifyErr := notifier.Ready(); notifyErr != nil {
		return fmt.Errorf("failed to report readiness to systemd: %w", notifyErr)
	}
	status(notifier, "serving on "+listener.Addr().String())

	// Serve returns once ctx is canceled and the running requests are drained,
	// so the deferred closes above never pull storage from under a request.
	// ErrServerClosed is the normal end of a graceful stop, not a failure.
	if err := server.Serve(ctx, listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("server error: %w", err)
	}
	slog.InfoContext(ctx, "Server stopped by context")
	return nil
}

// status sets the unit's status line; a failure to report is logged and ignored.
func status(notifier *sdnotify.Notifier, text string) {
	if err := notifier.Status(text); err != nil {
		slog.Warn("Failed to report startup status to systemd", "error", err)
	}
}

// mibProgress returns a reporter that keeps the unit's status line current during a module load; not safe for concurrent use.
func mibProgress(notifier *sdnotify.Notifier, phase string) mib.LoadProgress {
	reporting := true
	return func(done, total int, module string) {
		if !reporting {
			return
		}
		if err := notifier.Status(fmt.Sprintf("%s: %d/%d (%s)", phase, done, total, module)); err != nil {
			// Said once and then given up on. A broken notification socket
			// would otherwise put a line in the journal per module.
			slog.Warn("Progress reporting to systemd stopped", "done", done, "total", total, "error", err)
			reporting = false
		}
	}
}

// reloadOnSignal re-applies the alarm rules on SIGHUP; an invalid file leaves the running rules unchanged.
func reloadOnSignal(ctx context.Context, server *api.Server) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGHUP)
	defer signal.Stop(signals)

	for {
		select {
		case <-ctx.Done():
			return
		case <-signals:
			cfg, err := config.Load()
			if err != nil {
				slog.ErrorContext(ctx, "Reload refused, keeping the running rules", "error", err)
				continue
			}
			rules := alarm.RulesFrom(cfg.Alarms)
			server.ReloadAlarms(rules)
			slog.InfoContext(ctx, "Reloaded configuration", "alarm_rules", len(rules))
		}
	}
}

// configureMIB sets the web UI's own catalog path (never the poller's) and adds the shared uploaded/ directory to the search path.
func configureMIB(mibCfg *config.MIBConfig, catalogPath, mibFilesPath string) {
	mibCfg.StoragePath = catalogPath

	known := make(map[string]bool, len(mibCfg.Paths))
	for _, path := range mibCfg.Paths {
		known[path] = true
	}

	// The imported-MIB store plus the modules the base image ships.
	for _, path := range []string{
		filepath.Join(mibFilesPath, "uploaded"),
		"/app/mibs/standard",
		"/usr/share/snmp/mibs",
	} {
		if known[path] {
			continue
		}
		known[path] = true
		mibCfg.Paths = append(mibCfg.Paths, path)
	}
}
