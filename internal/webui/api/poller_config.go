package api

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/webui/storage"
)

// PollerConfigResponse represents the complete configuration for the poller
type PollerConfigResponse struct {
	Devices    []PollerDeviceConfig `json:"devices"`
	MIBModules []PollerMIBConfig    `json:"mib_modules"`
	Version    int64                `json:"version"`
}

// PollerDeviceConfig represents a device with its MIBs and objects for the poller
type PollerDeviceConfig struct {
	Name          string                        `json:"name"`
	Address       string                        `json:"address"`
	SNMPVersion   string                        `json:"snmp_version"`
	Community     string                        `json:"community,omitempty"`
	Username      string                        `json:"username,omitempty"`
	AuthProtocol  string                        `json:"auth_protocol,omitempty"`
	AuthPassword  string                        `json:"auth_password,omitempty"`
	PrivProtocol  string                        `json:"priv_protocol,omitempty"`
	PrivPassword  string                        `json:"priv_password,omitempty"`
	PollInterval  int                           `json:"poll_interval"`
	Enabled       bool                          `json:"enabled"`
	Profile       string                        `json:"profile"`
	Modules       []string                      `json:"modules,omitempty"`
	ModuleFilters map[string]PollerModuleFilter `json:"module_filters,omitempty"`
	Tags          map[string]string             `json:"tags,omitempty"`
}

// PollerModuleFilter narrows the objects the poller reads from one module.
//
// It mirrors the poller's own module filter: patterns are regular expressions
// matched against an object's OID or name, and excludes win over includes.
// It is config.ModuleFilter under another name: the poller reads that type, the
// YAML config declares it, and the control API carries it. Three copies of the
// same five fields is how they drift apart.
type PollerModuleFilter = config.ModuleFilter

// newPollerModuleFilter converts the filtering half of a stored assignment to
// what the poller is told.
func newPollerModuleFilter(a storage.MIBAssignment) PollerModuleFilter {
	return PollerModuleFilter{
		IncludeOIDs:  a.IncludeOIDs,
		ExcludeOIDs:  a.ExcludeOIDs,
		IncludeNames: a.IncludeNames,
		ExcludeNames: a.ExcludeNames,
		MaxOIDs:      a.MaxOIDs,
	}
}

// PollerMIBConfig represents a MIB module configuration
type PollerMIBConfig struct {
	Name    string   `json:"name"`
	Enabled bool     `json:"enabled"`
	OIDs    []string `json:"oids,omitempty"`
}

// handleGetPollerConfig returns the complete poller configuration
func (s *Server) handleGetPollerConfig(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	s.log().DebugContext(ctx, "Poller requested its configuration")

	// Get all devices from storage
	devices, err := s.storage.ListDevices(ctx)
	if err != nil {
		s.log().ErrorContext(ctx, "Failed to list devices", "error", err)
		http.Error(w, fmt.Sprintf("failed to list devices: %v", err), http.StatusInternalServerError)
		return
	}

	// Build the configuration response
	response := PollerConfigResponse{
		Devices:    make([]PollerDeviceConfig, 0, len(devices)),
		MIBModules: make([]PollerMIBConfig, 0),
		Version:    time.Now().Unix(),
	}

	// Process each device
	for _, device := range devices {
		deviceConfig, buildErr := s.buildPollerDeviceConfig(ctx, &device)
		if buildErr != nil {
			s.log().WarnContext(ctx, "Failed to build poller configuration for device", "device", device.Name, "id", device.ID, "error", buildErr)
			continue
		}
		response.Devices = append(response.Devices, *deviceConfig)
	}

	// Get all MIBs from storage
	mibs, err := s.storage.ListMIBs(ctx)
	if err != nil {
		s.log().WarnContext(ctx, "Failed to list MIBs", "error", err)
	} else {
		for _, mib := range mibs {
			mibConfig := PollerMIBConfig{
				Name:    mib.Name,
				Enabled: true,
				OIDs:    []string{}, // OIDs come from MIB parser
			}
			response.MIBModules = append(response.MIBModules, mibConfig)
		}
	}

	s.log().DebugContext(ctx, "Serving poller configuration",
		"devices", len(response.Devices), "modules", len(response.MIBModules), "version", response.Version)

	respondJSON(w, http.StatusOK, response)
}

// buildPollerDeviceConfig builds one device's poller config: enabled modules only, and 0 for an inherited interval.
func (s *Server) buildPollerDeviceConfig(ctx context.Context, device *storage.Device) (*PollerDeviceConfig, error) {
	selection, err := s.resolveDeviceModules(ctx, device.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve device modules: %w", err)
	}

	// Get MIBs from assigned profiles
	profiles, err := s.storage.GetDeviceProfiles(ctx, device.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get device profiles: %w", err)
	}

	// The first profile's name is sent whenever the device has any profile, even
	// when MIBs are also assigned to it directly.
	profileName := ""
	if len(profiles) > 0 {
		profileName = profiles[0].Name
	}

	// Format address with port
	address := formatDeviceAddress(device.Address, device.Port)

	// Tags become labels on every sample, so only values stable for the device's life belong here.
	tags := make(map[string]string)
	tags["source"] = "webui"

	// A record from before the version was checked may spell it in a way the poller refuses.
	version, err := storage.ParseSNMPVersion(device.SNMPVersion)
	if err != nil {
		version = device.SNMPVersion
	}

	return &PollerDeviceConfig{
		Name:        device.Name,
		Address:     address,
		SNMPVersion: version,
		Community:   device.Community,

		// The poller has read these fields since it was written; nothing ever
		// filled them, because the store had nowhere to keep them. A v3 device
		// therefore reached the agent with no username and was refused.
		Username:     device.Username,
		AuthProtocol: device.AuthProtocol,
		AuthPassword: device.AuthPassword,
		PrivProtocol: device.PrivProtocol,
		PrivPassword: device.PrivPassword,

		PollInterval:  storage.PollIntervalOf(device),
		Enabled:       storage.EnabledOf(device),
		Profile:       profileName,
		Modules:       selection.Modules,
		ModuleFilters: selection.Filters,
		Tags:          tags,
	}, nil
}

// formatDeviceAddress formats device address with port
func formatDeviceAddress(address string, port int) string {
	if port == 0 || port == 161 {
		return address
	}
	return fmt.Sprintf("%s:%d", address, port)
}
