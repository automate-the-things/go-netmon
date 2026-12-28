// Command go-netmon runs the SNMP poller: it loads MIBs, polls the configured
// devices and writes the results to Prometheus.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"golang.org/x/sync/errgroup"

	"github.com/jeremyhahn/go-netmon/internal/api"
	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/logging"
	"github.com/jeremyhahn/go-netmon/internal/metrics"
	"github.com/jeremyhahn/go-netmon/internal/mib/loader"
	"github.com/jeremyhahn/go-netmon/internal/poller"
	"github.com/jeremyhahn/go-netmon/internal/snmp"
)

// Build metadata, set via -ldflags at build time (the Makefile's
// VERSION_LDFLAGS).
var (
	version   = "dev"
	gitCommit = "unknown"
	buildDate = "unknown"
)

var (
	// Internal metrics for go-netmon itself
	pollCounter = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "gonetmon_polls_total",
			Help: "Total number of SNMP polls performed",
		},
		[]string{"device", "status"},
	)
	pollDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "gonetmon_poll_duration_seconds",
			Help:    "Duration of SNMP polls",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"device"},
	)
	// Export health metrics are registered by internal/metrics, beside the exporter.
)

// pollerDevicePath is followed by a device name as one escaped path segment.
const pollerDevicePath = "/api/poller/devices/"

// pollerDeviceHandler serves the operations on one device of the poller and its status.
func pollerDeviceHandler(pollerHandler *api.PollerControlHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Check if this is a status request. The escaped path keeps a slash in
		// the device name apart from the one in front of "status", and a device
		// can itself be named "status".
		if strings.HasSuffix(strings.TrimPrefix(r.URL.EscapedPath(), pollerDevicePath), "/status") {
			if r.Method == http.MethodGet {
				pollerHandler.HandleGetDeviceStatus(w, r)
			} else {
				w.WriteHeader(http.StatusMethodNotAllowed)
			}
			return
		}

		// Otherwise it's a device operation
		switch r.Method {
		case http.MethodPut:
			pollerHandler.HandleUpdateDevice(w, r)
		case http.MethodDelete:
			pollerHandler.HandleRemoveDevice(w, r)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}
}

func init() {
	// Register internal metrics
	prometheus.MustRegister(pollCounter)
	prometheus.MustRegister(pollDuration)
}

// logExportLoss logs an exporter error and says how many samples a DroppedError lost.
func logExportLoss(during string, err error) {
	var dropped *metrics.DroppedError
	if errors.As(err, &dropped) {
		slog.Error("DATA LOSS: samples never reached Prometheus",
			"samples", dropped.Samples, "during", during, "error", err)
		return
	}
	slog.Error("Prometheus exporter error", "during", during, "error", err)
}

// versionBanner is the first line the poller logs: the version it was built from.
func versionBanner() string {
	return fmt.Sprintf("go-netmon %s (commit %s, built %s) - SNMP Monitoring Service", version, gitCommit, buildDate)
}

func main() {
	log.Print(versionBanner())

	// Check for WebUI sync mode
	webuiURL := os.Getenv("WEBUI_URL")
	syncEnabled := webuiURL != ""

	if syncEnabled {
		log.Printf("WebUI configuration sync enabled: %s", webuiURL)
	}

	// Load configuration. The listen addresses resolve flags > env > file >
	// defaults; a flag left unset does not mask the environment or the file.
	flag.String("api-listen", "", "API listen address (config api.listen_address, env NETMON_API_LISTEN_ADDRESS)")
	flag.String("metrics-listen", "", "Metrics listen address (config metrics.listen_address, env NETMON_METRICS_LISTEN_ADDRESS)")
	flag.Parse()
	cfg, err := config.LoadWithOverrides(config.FlagOverrides(flag.CommandLine, map[string]string{
		"api-listen":     config.KeyAPIListen,
		"metrics-listen": config.KeyMetricsListen,
	}))
	if err != nil {
		log.Fatalf("Failed to load configuration: %v", err)
	}

	logger, logCloser, err := logging.New(cfg.Logging)
	if err != nil {
		log.Fatalf("Application error: failed to initialize logging: %v", err)
	}
	logging.SetDefault(logger)
	slog.Info("Logging initialized",
		"log_level", cfg.Logging.Level, "log_format", cfg.Logging.Format, "log_output", cfg.Logging.Output)
	slog.Info("Loaded configuration", "devices", len(cfg.Devices))

	err = runUntilSignal(cfg, logger, webuiURL)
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

// runUntilSignal owns the cancellable context so that main can exit through
// os.Exit without stranding a deferred cancel.
func runUntilSignal(cfg *config.Config, logger *slog.Logger, webuiURL string) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)

	go func() {
		sig := <-sigChan
		slog.Info("Received shutdown signal", "signal", sig.String())
		slog.Info("Initiating graceful shutdown...")
		cancel()
	}()

	return run(ctx, cfg, logger, webuiURL)
}

// dashboardPath is where generated Grafana dashboards are written; DASHBOARD_PATH overrides it.
func dashboardPath() string {
	if envPath := os.Getenv("DASHBOARD_PATH"); envPath != "" {
		return envPath
	}
	return "/app/dashboards"
}

func run(ctx context.Context, cfg *config.Config, logger *slog.Logger, webuiURL string) error {
	// Ensure uploaded MIBs path is included in MIB search paths
	// This is shared with the WebUI via Docker volume
	uploadedMIBPath := "/app/data/uploaded"
	if envPath := os.Getenv("MIB_UPLOADED_PATH"); envPath != "" {
		uploadedMIBPath = envPath
	}

	// Add uploaded path if not already present
	hasUploadedPath := false
	for _, p := range cfg.MIB.Paths {
		if p == uploadedMIBPath {
			hasUploadedPath = true
			break
		}
	}
	if !hasUploadedPath {
		cfg.MIB.Paths = append(cfg.MIB.Paths, uploadedMIBPath)
		slog.InfoContext(ctx, "Added uploaded MIBs path to search paths", "path", uploadedMIBPath)
	}

	slog.InfoContext(ctx, "MIB search paths", "paths", cfg.MIB.Paths)

	// Initialize MIB loader
	slog.InfoContext(ctx, "Initializing MIB loader...")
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

	// Load all configured MIBs
	slog.InfoContext(ctx, "Loading MIB modules...")
	if loadErr := mibLoader.Load(); loadErr != nil {
		return fmt.Errorf("failed to load MIBs: %w", loadErr)
	}
	slog.InfoContext(ctx, "MIB modules loaded successfully")

	// Create Prometheus exporter
	slog.InfoContext(ctx, "Initializing Prometheus exporter", "remote_write_url", cfg.Prometheus.RemoteWriteURL)
	flushInterval := time.Duration(cfg.Prometheus.FlushInterval) * time.Second

	exporter, err := metrics.NewPrometheusExporter(
		cfg.Prometheus.RemoteWriteURL,
		cfg.Prometheus.BatchSize,
		flushInterval,
		mibLoader.GetStorage(), // Pass MIB storage for generic index extraction
	)
	if err != nil {
		return fmt.Errorf("failed to create Prometheus exporter: %w", err)
	}
	defer func() {
		slog.InfoContext(ctx, "Flushing and closing Prometheus exporter...")
		flushCtx, flushCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer flushCancel()

		if err := exporter.Flush(flushCtx); err != nil {
			logExportLoss("flushing before shutdown", err)
		}

		if err := exporter.Close(); err != nil {
			logExportLoss("closing the exporter", err)
		}
	}()

	// Create poller
	slog.InfoContext(ctx, "Initializing SNMP poller...")
	// The poller's per-OID tracing is gated on the logger, so logging.level
	// decides whether the polling path logs a line per OID per poll.
	poll := poller.NewWithExporter(cfg, mibLoader, exporter, poller.WithLogger(logger))

	// If WebUI sync is enabled, fetch configuration from WebUI
	if webuiURL != "" {
		if err := syncConfigurationFromWebUI(ctx, poll, webuiURL); err != nil {
			slog.WarnContext(ctx, "Failed to sync configuration from WebUI", "error", err)
			slog.InfoContext(ctx, "Continuing with local configuration...")
		}
	}

	// Publish the metric catalog once here, if this collector is the designated emitter.
	if cfg.Prometheus.CatalogEmissionEnabled() {
		catalog := metrics.NewCatalogEmitterFor(exporter)
		catalog.Start(ctx)
		defer func() {
			slog.InfoContext(ctx, "Stopping metric catalog emitter...")
			catalog.Stop()
		}()
		slog.InfoContext(ctx, "Publishing the metric catalog", "interval", metrics.CatalogInterval.String())
	} else {
		slog.InfoContext(ctx, "Metric catalog emission is disabled; another collector must be designated to publish it")
	}

	// Start poller
	slog.InfoContext(ctx, "Starting SNMP poller...")
	// Registered before Start, which can fail with some workers running: they
	// and the results reader have to end before the log file is closed.
	var results sync.WaitGroup
	defer func() {
		slog.InfoContext(ctx, "Stopping poller...")
		if err := poll.Stop(); err != nil {
			slog.ErrorContext(ctx, "Error stopping poller", "error", err)
		}
		results.Wait()
	}()
	if err := poll.Start(ctx); err != nil {
		return fmt.Errorf("failed to start poller: %w", err)
	}

	// Get enabled devices count
	enabledDevices := cfg.GetEnabledDevices()
	slog.InfoContext(ctx, "Poller started successfully", "enabled_devices", len(enabledDevices))

	// Create poller handler with status tracker (needed for processPollResults)
	pollerHandler := api.NewPollerControlHandler(poll, cfg)
	statusTracker := pollerHandler.GetStatusTracker()

	// Start background goroutine to process poll results
	results.Go(func() { processPollResults(ctx, poll, statusTracker) })

	// Use errgroup for managing HTTP servers
	g, gCtx := errgroup.WithContext(ctx)

	// Start metrics HTTP server
	metricsServer := &http.Server{
		Addr:    cfg.Metrics.ListenAddress,
		Handler: promhttp.Handler(),
	}

	g.Go(func() error {
		slog.InfoContext(ctx, "Starting metrics server", "address", cfg.Metrics.ListenAddress)
		if err := metricsServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			return fmt.Errorf("metrics server error: %w", err)
		}
		return nil
	})

	// Shutdown metrics server on context cancellation
	g.Go(func() error {
		<-gCtx.Done()
		slog.InfoContext(ctx, "Shutting down metrics server...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return metricsServer.Shutdown(shutdownCtx)
	})

	// Start API server
	apiMux := http.NewServeMux()

	// Health check endpoint
	apiMux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		fmt.Fprintf(w, `{"status":"healthy","version":"%s"}`, version)
	})

	// Dashboard endpoints
	dashboardHandler := NewDashboardHandler(mibLoader, dashboardPath())
	apiMux.HandleFunc("/api/dashboards/generate", dashboardHandler.HandleGenerate)
	apiMux.HandleFunc("/api/dashboards/list", dashboardHandler.HandleList)

	// Poller control endpoints (pollerHandler created earlier for status tracking)
	apiMux.HandleFunc("/api/poller/devices", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			pollerHandler.HandleListDevices(w, r)
		case http.MethodPost:
			pollerHandler.HandleRegisterDevice(w, r)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})

	// Device-specific endpoints (PUT, DELETE, GET status)
	apiMux.HandleFunc(pollerDevicePath, pollerDeviceHandler(pollerHandler))

	// Device endpoints (placeholder for future implementation)
	apiMux.HandleFunc("/api/devices", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		devices := cfg.GetEnabledDevices()
		fmt.Fprintf(w, `{"devices":%d}`, len(devices))
	})

	// OID Learner endpoint - displays dynamically discovered tables
	apiMux.HandleFunc("/api/oid-learner/tables", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if learner := exporter.GetOIDLearner(); learner != nil {
			tables := learner.GetAllLearnedTables()
			stats := learner.GetStats()

			// Encode response
			if err := json.NewEncoder(w).Encode(map[string]interface{}{
				"tables": tables,
				"stats":  stats,
			}); err != nil {
				http.Error(w, "Failed to encode response", http.StatusInternalServerError)
			}
		} else {
			fmt.Fprintf(w, `{"tables":{},"stats":{"message":"OID learner not available"}}`)
		}
	})

	apiServer := &http.Server{
		Addr:    cfg.API.ListenAddress,
		Handler: apiMux,
	}

	g.Go(func() error {
		slog.InfoContext(ctx, "Starting API server", "address", cfg.API.ListenAddress)
		if err := apiServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			return fmt.Errorf("API server error: %w", err)
		}
		return nil
	})

	// Shutdown API server on context cancellation
	g.Go(func() error {
		<-gCtx.Done()
		slog.InfoContext(ctx, "Shutting down API server...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return apiServer.Shutdown(shutdownCtx)
	})

	// Wait for all goroutines to complete
	if err := g.Wait(); err != nil {
		return fmt.Errorf("server error: %w", err)
	}

	return nil
}

// syncConfigurationFromWebUI fetches configuration from WebUI and applies it to the poller
func syncConfigurationFromWebUI(ctx context.Context, poll *poller.Poller, webuiURL string) error {
	slog.InfoContext(ctx, "Synchronizing configuration from WebUI", "url", webuiURL)

	// Create config sync client
	syncClient := poller.NewConfigSyncClient(webuiURL, 30*time.Second)

	// Fetch configuration with retry
	syncConfig, err := syncClient.SyncConfiguration(ctx)
	if err != nil {
		return fmt.Errorf("failed to fetch configuration: %w", err)
	}

	// Apply configuration to poller
	if err := poller.ApplyConfiguration(ctx, poll, syncConfig); err != nil {
		return fmt.Errorf("failed to apply configuration: %w", err)
	}

	return nil
}

// processPollResults processes polling results in the background
func processPollResults(ctx context.Context, poll *poller.Poller, statusTracker *api.StatusTracker) {
	resultChan := poll.Results()

	for {
		select {
		case <-ctx.Done():
			return
		case result, ok := <-resultChan:
			if !ok {
				// Channel closed
				return
			}

			// Process the result
			if result.Error != nil {
				pollCounter.WithLabelValues(result.DeviceName, "error").Inc()
				slog.WarnContext(ctx, "Poll error", "device", result.DeviceName, "error", result.Error)

				// Update status tracker with failure
				if statusTracker != nil {
					statusTracker.UpdatePollError(result.DeviceName, result.Error)
				}
			} else {
				pollCounter.WithLabelValues(result.DeviceName, "success").Inc()

				// Calculate poll duration
				duration := time.Since(result.Timestamp).Seconds()
				pollDuration.WithLabelValues(result.DeviceName).Observe(duration)

				// Count answered varbinds: NoSuchObject replies are not metrics.
				collected := snmp.CountValues(result.Results)
				slog.DebugContext(ctx, "Poll successful", "device", result.DeviceName,
					"results", collected, "oids", len(result.Results), "seconds", duration)

				// Update status tracker with success
				if statusTracker != nil {
					statusTracker.UpdatePollSuccess(result.DeviceName, collected)
				}

				// Export success is tracked by the exporter, not by a successful poll.
			}
		}
	}
}
