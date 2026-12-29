package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/grafana/builder"
	"github.com/jeremyhahn/go-netmon/internal/grafana/template"
	"github.com/jeremyhahn/go-netmon/internal/mib/loader"
	"github.com/jeremyhahn/go-netmon/internal/mib/storage"
)

// DashboardHandler handles dashboard generation requests
type DashboardHandler struct {
	mibLoader *loader.Loader
	outputDir string
}

// NewDashboardHandler creates a new dashboard handler
func NewDashboardHandler(mibLoader *loader.Loader, outputDir string) *DashboardHandler {
	return &DashboardHandler{
		mibLoader: mibLoader,
		outputDir: outputDir,
	}
}

// requireStorage returns the MIB store, or answers the request with an error
// and reports false when there is none.
func (h *DashboardHandler) requireStorage(w http.ResponseWriter) (*storage.Storage, bool) {
	mibStorage := h.mibLoader.GetStorage()
	if mibStorage == nil {
		http.Error(w, "MIB storage not available", http.StatusInternalServerError)
		return nil, false
	}
	return mibStorage, true
}

// HandleGenerate generates dashboards via HTTP endpoint
func (h *DashboardHandler) HandleGenerate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	slog.DebugContext(r.Context(), "Dashboard generation requested via API")
	start := time.Now()

	mibStorage, ok := h.requireStorage(w)
	if !ok {
		return
	}

	// Create builder
	b := builder.New(nil, mibStorage)

	// Generate all dashboards
	specs, failures, err := b.GenerateAll()
	if err != nil {
		slog.ErrorContext(r.Context(), "Failed to generate dashboards", "error", err)
		http.Error(w, fmt.Sprintf("Failed to generate dashboards: %v", err), http.StatusInternalServerError)
		return
	}

	// The dashboards that worked are still served.
	for _, failure := range failures {
		if !errors.Is(failure, builder.ErrNothingToShow) {
			slog.WarnContext(r.Context(), "No dashboard for module", "module", failure.Module, "error", failure.Err)
		}
	}

	// Write to files
	writer := template.NewWriter(h.outputDir)
	if err := writer.WriteAllSpecs(specs); err != nil {
		slog.ErrorContext(r.Context(), "Failed to write dashboards", "error", err)
		http.Error(w, fmt.Sprintf("Failed to write dashboards: %v", err), http.StatusInternalServerError)
		return
	}

	// Generate index
	if err := writer.GenerateIndexFromSpecs(specs); err != nil {
		slog.WarnContext(r.Context(), "Failed to generate dashboard index", "error", err)
		// Don't fail the request if index generation fails
	}

	duration := time.Since(start)

	response := map[string]interface{}{
		"success":    true,
		"dashboards": len(specs),
		"output_dir": h.outputDir,
		"duration":   duration.String(),
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(response); err != nil {
		slog.WarnContext(r.Context(), "Failed to encode dashboard response", "error", err)
	}

	slog.InfoContext(r.Context(), "Generated dashboards", "count", len(specs), "duration", duration)
}

// HandleList lists available modules
func (h *DashboardHandler) HandleList(w http.ResponseWriter, r *http.Request) {
	mibStorage, ok := h.requireStorage(w)
	if !ok {
		return
	}

	modules, err := mibStorage.ListModules()
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to list modules: %v", err), http.StatusInternalServerError)
		return
	}

	response := map[string]interface{}{
		"modules": modules,
		"count":   len(modules),
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(response); err != nil {
		slog.WarnContext(r.Context(), "Failed to encode dashboard response", "error", err)
	}
}
