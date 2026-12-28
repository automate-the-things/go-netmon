// Package api exposes the poller's own HTTP control surface: device
// registration and poll status.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/poller"
	"github.com/jeremyhahn/go-netmon/internal/snmppolicy"
)

// PollerControlHandler provides REST API endpoints for controlling the SNMP poller
type PollerControlHandler struct {
	poller        *poller.Poller
	statusTracker *StatusTracker
	config        *config.Config
}

// NewPollerControlHandler creates a new PollerControlHandler instance
func NewPollerControlHandler(p *poller.Poller, cfg *config.Config) *PollerControlHandler {
	return &PollerControlHandler{
		poller:        p,
		statusTracker: NewStatusTracker(),
		config:        cfg,
	}
}

// GetStatusTracker returns the status tracker instance
func (h *PollerControlHandler) GetStatusTracker() *StatusTracker {
	return h.statusTracker
}

// RegisterDeviceRequest represents the request body for registering a device
type RegisterDeviceRequest struct {
	Name         string            `json:"name"`
	Address      string            `json:"address"`
	SNMPVersion  string            `json:"snmp_version"`
	Community    string            `json:"community,omitempty"`
	Username     string            `json:"username,omitempty"`
	AuthProtocol string            `json:"auth_protocol,omitempty"`
	AuthPassword string            `json:"auth_password,omitempty"`
	PrivProtocol string            `json:"priv_protocol,omitempty"`
	PrivPassword string            `json:"priv_password,omitempty"`
	PollInterval int               `json:"poll_interval"`
	Enabled      bool              `json:"enabled"`
	Modules      []string          `json:"modules,omitempty"`
	Profile      string            `json:"profile"`
	Tags         map[string]string `json:"tags,omitempty"`

	// ModuleFilters narrows what is polled within a module, keyed by module
	// name. A module with no entry is polled in full.
	ModuleFilters map[string]config.ModuleFilter `json:"module_filters,omitempty"`
}

// DeviceResponse represents a device in API responses
type DeviceResponse struct {
	Name         string            `json:"name"`
	Address      string            `json:"address"`
	SNMPVersion  string            `json:"snmp_version"`
	PollInterval int               `json:"poll_interval"`
	Enabled      bool              `json:"enabled"`
	Profile      string            `json:"profile"`
	Modules      []string          `json:"modules,omitempty"`
	Tags         map[string]string `json:"tags,omitempty"`
	Status       *DeviceStatus     `json:"status,omitempty"`
}

// ErrorResponse represents an error response
type ErrorResponse struct {
	Error   string `json:"error"`
	Message string `json:"message,omitempty"`
}

// ListDevicesResponse represents the response for listing devices
type ListDevicesResponse struct {
	Devices []DeviceResponse `json:"devices"`
	Count   int              `json:"count"`
}

// HandleRegisterDevice handles POST /api/poller/devices - Register a new device
func (h *PollerControlHandler) HandleRegisterDevice(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.respondError(w, http.StatusMethodNotAllowed, "method not allowed", "")
		return
	}

	var req RegisterDeviceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.respondError(w, http.StatusBadRequest, "invalid request body", err.Error())
		return
	}

	// Validate required fields
	if err := h.validateRegisterRequest(&req); err != nil {
		h.respondError(w, http.StatusBadRequest, "validation failed", err.Error())
		return
	}

	// Convert request to config.Device
	device := h.requestToDevice(&req)

	// Add device to poller
	ctx := r.Context()
	if err := h.poller.AddDevice(ctx, device); err != nil {
		slog.ErrorContext(ctx, "Failed to register device", "device", req.Name, "error", err)
		h.respondError(w, registerFailureStatus(err), "failed to register device", err.Error())
		return
	}

	h.initializeStatus(device)

	slog.InfoContext(ctx, "Successfully registered device",
		"device", device.Name, "address", device.Address, "profile", device.Profile)

	// Return the created device
	resp := h.deviceToResponse(device)
	h.respondJSON(w, http.StatusCreated, resp)
}

// registerFailureStatus answers 409 for a name already polled, 500 otherwise.
func registerFailureStatus(err error) int {
	var exists *poller.DeviceExistsError
	if errors.As(err, &exists) {
		return http.StatusConflict
	}
	return http.StatusInternalServerError
}

// HandleUpdateDevice handles PUT /api/poller/devices/{name} - Update an existing device
func (h *PollerControlHandler) HandleUpdateDevice(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		h.respondError(w, http.StatusMethodNotAllowed, "method not allowed", "")
		return
	}

	// Extract device name from URL path
	deviceName := h.extractDeviceName(r.URL.EscapedPath())
	if deviceName == "" {
		h.respondError(w, http.StatusBadRequest, "device name is required", "")
		return
	}

	var req RegisterDeviceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.respondError(w, http.StatusBadRequest, "invalid request body", err.Error())
		return
	}

	// Ensure name matches URL
	if req.Name != "" && req.Name != deviceName {
		h.respondError(w, http.StatusBadRequest, "device name mismatch",
			"name in body must match name in URL")
		return
	}
	req.Name = deviceName

	// Validate request
	if err := h.validateRegisterRequest(&req); err != nil {
		h.respondError(w, http.StatusBadRequest, "validation failed", err.Error())
		return
	}

	// Convert request to config.Device
	device := h.requestToDevice(&req)

	// A failed update leaves the old device polled.
	if err := h.poller.UpdateDevice(r.Context(), device); err != nil {
		slog.ErrorContext(r.Context(), "Failed to update device", "device", deviceName, "error", err)
		h.respondError(w, http.StatusInternalServerError, "failed to update device", err.Error())
		return
	}

	h.initializeStatus(device)

	slog.InfoContext(r.Context(), "Successfully updated device", "device", deviceName)

	// Return the updated device
	resp := h.deviceToResponse(device)
	h.respondJSON(w, http.StatusOK, resp)
}

// HandleRemoveDevice handles DELETE /api/poller/devices/{name} - Remove a device
func (h *PollerControlHandler) HandleRemoveDevice(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		h.respondError(w, http.StatusMethodNotAllowed, "method not allowed", "")
		return
	}

	// Extract device name from URL path
	deviceName := h.extractDeviceName(r.URL.EscapedPath())
	if deviceName == "" {
		h.respondError(w, http.StatusBadRequest, "device name is required", "")
		return
	}

	// Remove device from poller
	if err := h.poller.RemoveDevice(deviceName); err != nil {
		slog.ErrorContext(r.Context(), "Failed to remove device", "device", deviceName, "error", err)
		h.respondError(w, http.StatusNotFound, "device not found", err.Error())
		return
	}

	// Remove from status tracker
	h.statusTracker.RemoveDevice(deviceName)

	slog.InfoContext(r.Context(), "Successfully removed device", "device", deviceName)

	// Return success response
	h.respondJSON(w, http.StatusOK, map[string]string{
		"message": "device removed successfully",
		"device":  deviceName,
	})
}

// HandleListDevices handles GET /api/poller/devices - List all devices
func (h *PollerControlHandler) HandleListDevices(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.respondError(w, http.StatusMethodNotAllowed, "method not allowed", "")
		return
	}

	// Get worker status from poller
	workerStatus := h.poller.GetWorkerStatus()

	// Build device list with status
	devices := make([]DeviceResponse, 0, len(workerStatus))
	for _, worker := range workerStatus {
		// Create device response from worker's device config
		device := DeviceResponse{
			Name:         worker.Device.Name,
			Address:      worker.Device.Address,
			SNMPVersion:  worker.Device.SNMPVersion,
			PollInterval: worker.Device.PollInterval,
			Enabled:      worker.Running,
			Profile:      worker.Device.Profile,
			Modules:      worker.Device.Modules,
			Tags:         worker.Device.Tags,
			Status:       h.workerStatus(worker),
		}

		devices = append(devices, device)
	}

	resp := ListDevicesResponse{
		Devices: devices,
		Count:   len(devices),
	}

	h.respondJSON(w, http.StatusOK, resp)
}

// HandleGetDeviceStatus handles GET /api/poller/devices/{name}/status - Get device status
func (h *PollerControlHandler) HandleGetDeviceStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.respondError(w, http.StatusMethodNotAllowed, "method not allowed", "")
		return
	}

	// Extract device name from URL path
	deviceName := h.extractStatusDeviceName(r.URL.EscapedPath())
	if deviceName == "" {
		h.respondError(w, http.StatusBadRequest, "device name is required", "")
		return
	}

	status := h.deviceStatus(deviceName)
	if status == nil {
		h.respondError(w, http.StatusNotFound, "device not found",
			fmt.Sprintf("no status available for device: %s", deviceName))
		return
	}

	h.respondJSON(w, http.StatusOK, status)
}

// initializeStatus starts tracking a device the poller has just taken on.
// requestToDevice has already given it an interval.
func (h *PollerControlHandler) initializeStatus(device *config.Device) {
	h.statusTracker.InitializeDevice(device.Name, fmt.Sprintf("%ds", device.PollInterval), device.Tags)
}

// deviceStatus returns a device's status; nil only when neither the tracker nor the poller knows the device.
func (h *PollerControlHandler) deviceStatus(deviceName string) *DeviceStatus {
	worker, polling := h.poller.WorkerStatus(deviceName)
	if !polling {
		return h.statusTracker.GetStatus(deviceName)
	}
	return h.workerStatus(worker)
}

// workerStatus merges the tracker's last poll of a device with the poller's reachability.
func (h *PollerControlHandler) workerStatus(worker poller.WorkerStatus) *DeviceStatus {
	status := h.statusTracker.GetStatus(worker.DeviceName)
	if status == nil {
		status = neverPolled(worker)
	}
	applyReachability(status, worker)

	return status
}

// neverPolled describes a device the poller has a worker for but which has not
// yet produced a poll result. Its zero LastPollTime is the point: it is what
// distinguishes a device that has never been polled from one whose polls fail.
func neverPolled(worker poller.WorkerStatus) *DeviceStatus {
	status := &DeviceStatus{
		Name:         worker.DeviceName,
		PollInterval: worker.Interval.String(),
	}
	if worker.Device != nil {
		status.Tags = worker.Device.Tags
	}
	return status
}

// applyReachability copies the poller's view, including the interval, onto a device's status.
func applyReachability(status *DeviceStatus, worker poller.WorkerStatus) {
	status.Unreachable = worker.Unreachable
	status.ConsecutiveFailures = worker.ConsecutiveFailures
	status.NextPollTime = worker.NextPoll
	status.PollInterval = worker.Interval.String()
}

// Helper methods

// validateRegisterRequest validates the register device request
func (h *PollerControlHandler) validateRegisterRequest(req *RegisterDeviceRequest) error {
	if req.Name == "" {
		return errors.New("name is required")
	}
	if req.Address == "" {
		return errors.New("address is required")
	}
	if req.SNMPVersion == "" {
		return errors.New("snmp_version is required")
	}
	if req.SNMPVersion != "1" && req.SNMPVersion != "2c" && req.SNMPVersion != "3" {
		return errors.New("snmp_version must be '1', '2c' or '3'")
	}
	if err := snmppolicy.Check(req.SNMPVersion, req.AuthProtocol, req.PrivProtocol); err != nil {
		return err
	}
	if (req.SNMPVersion == "1" || req.SNMPVersion == "2c") && req.Community == "" {
		return errors.New("community is required for SNMPv1 and SNMPv2c")
	}
	if req.SNMPVersion == "3" && req.Username == "" {
		return errors.New("username is required for SNMPv3")
	}
	if req.PollInterval < 0 {
		return errors.New("poll_interval must be non-negative")
	}

	return nil
}

// requestToDevice converts a RegisterDeviceRequest to a config.Device
func (h *PollerControlHandler) requestToDevice(req *RegisterDeviceRequest) *config.Device {
	device := &config.Device{
		Name:          req.Name,
		Address:       req.Address,
		SNMPVersion:   req.SNMPVersion,
		Community:     req.Community,
		Username:      req.Username,
		AuthProtocol:  req.AuthProtocol,
		AuthPassword:  req.AuthPassword,
		PrivProtocol:  req.PrivProtocol,
		PrivPassword:  req.PrivPassword,
		PollInterval:  req.PollInterval,
		Enabled:       req.Enabled,
		Modules:       req.Modules,
		ModuleFilters: req.ModuleFilters,
		Profile:       req.Profile,
		Tags:          req.Tags,
	}

	// Set defaults
	if device.Profile == "" {
		device.Profile = "default"
	}
	if device.PollInterval == 0 {
		device.PollInterval = h.config.Global.DefaultPollInterval
	}

	return device
}

// deviceToResponse converts a config.Device to a DeviceResponse
func (h *PollerControlHandler) deviceToResponse(device *config.Device) DeviceResponse {
	return DeviceResponse{
		Name:         device.Name,
		Address:      device.Address,
		SNMPVersion:  device.SNMPVersion,
		PollInterval: device.PollInterval,
		Enabled:      device.Enabled,
		Profile:      device.Profile,
		Modules:      device.Modules,
		Tags:         device.Tags,
	}
}

// extractDeviceName returns the device named by the escaped path of a device operation, /api/poller/devices/{name}.
// A path of any other shape, the status path included, names no device. A trailing slash is ignored.
func (h *PollerControlHandler) extractDeviceName(escapedPath string) string {
	return deviceNameIn(strings.TrimSuffix(escapedPath, "/"))
}

// extractStatusDeviceName returns the device named by the escaped path of a status read, /api/poller/devices/{name}/status.
// A path of any other shape names no device. A trailing slash is ignored.
func (h *PollerControlHandler) extractStatusDeviceName(escapedPath string) string {
	devicePath, isStatus := strings.CutSuffix(strings.TrimSuffix(escapedPath, "/"), "/status")
	if !isStatus {
		return ""
	}
	return deviceNameIn(devicePath)
}

// deviceNameIn returns the name in /api/poller/devices/{name}, or "" for any other path.
//
// The name is one segment of the path and is decoded once, so a name with a
// slash in it is not taken for the shorter name in front of the slash.
func deviceNameIn(escapedPath string) string {
	// ["", "api", "poller", "devices", "{name}"]
	parts := strings.Split(escapedPath, "/")
	if len(parts) != 5 {
		return ""
	}

	name, err := url.PathUnescape(parts[4])
	if err != nil {
		return ""
	}

	return name
}

// respondJSON sends a JSON response
func (h *PollerControlHandler) respondJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)

	if err := json.NewEncoder(w).Encode(data); err != nil {
		slog.Error("Error encoding JSON response", "error", err)
	}
}

// respondError sends an error response
func (h *PollerControlHandler) respondError(w http.ResponseWriter, status int, reason, message string) {
	resp := ErrorResponse{
		Error:   reason,
		Message: message,
	}
	h.respondJSON(w, status, resp)
}
