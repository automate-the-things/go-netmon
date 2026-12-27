package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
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

	log.Println("Dashboard generation requested via API")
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
		log.Printf("Failed to generate dashboards: %v", err)
		http.Error(w, fmt.Sprintf("Failed to generate dashboards: %v", err), http.StatusInternalServerError)
		return
	}

	// The dashboards that worked are still served.
	for _, failure := range failures {
		if !errors.Is(failure, builder.ErrNothingToShow) {
			log.Printf("No dashboard for module %q: %v", failure.Module, failure.Err)
		}
	}

	// Write to files
	writer := template.NewWriter(h.outputDir)
	if err := writer.WriteAllSpecs(specs); err != nil {
		log.Printf("Failed to write dashboards: %v", err)
		http.Error(w, fmt.Sprintf("Failed to write dashboards: %v", err), http.StatusInternalServerError)
		return
	}

	// Generate index
	if err := writer.GenerateIndexFromSpecs(specs); err != nil {
		log.Printf("Warning: Failed to generate index: %v", err)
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
		log.Printf("dashboard: encoding response: %v", err)
	}

	log.Printf("Generated %d dashboards in %v", len(specs), duration)
}

// HandleList lists available modules
func (h *DashboardHandler) HandleList(w http.ResponseWriter, _ *http.Request) {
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
		log.Printf("dashboard: encoding response: %v", err)
	}
}
