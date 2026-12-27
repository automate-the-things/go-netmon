package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/gorilla/mux"

	"github.com/jeremyhahn/go-netmon/internal/webui/client"
)

// deviceStatus is the single implementation of a device's status, returning typed errors for each failure.
func (s *Server) deviceStatus(ctx context.Context, deviceName string) (*client.DeviceStatus, error) {
	if deviceName == "" {
		return nil, &DeviceNameRequiredError{}
	}
	if s.pollerClient == nil {
		return nil, &PollerUnconfiguredError{}
	}

	status, err := s.pollerClient.GetDeviceStatus(ctx, deviceName)
	if err != nil {
		if isUnknownToPoller(err) {
			return nil, &DeviceNotPolledError{Device: deviceName, Err: err}
		}
		return nil, &PollerUnavailableError{Device: deviceName, Err: err}
	}

	return status, nil
}

// isUnknownToPoller reports whether the poller answered that it has no such device (its 404 message).
func isUnknownToPoller(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "not found") || strings.Contains(msg, "404")
}

// writeDeviceStatusError maps a status failure onto the HTTP status codes the
// per-device endpoints have always returned.
func writeDeviceStatusError(w http.ResponseWriter, err error) {
	var nameRequired *DeviceNameRequiredError
	if errors.As(err, &nameRequired) {
		http.Error(w, "device name is required", http.StatusBadRequest)
		return
	}

	var unconfigured *PollerUnconfiguredError
	if errors.As(err, &unconfigured) {
		http.Error(w, "poller client not configured", http.StatusServiceUnavailable)
		return
	}

	var notPolled *DeviceNotPolledError
	if errors.As(err, &notPolled) {
		slog.Warn("The poller does not know the device", "device", notPolled.Device)
		http.Error(w, "device not found in poller", http.StatusNotFound)
		return
	}

	slog.Error("Failed to get device status from the poller", "error", loggedStatusError(err))
	http.Error(w, "poller service unavailable", http.StatusServiceUnavailable)
}

// loggedStatusError is the text of a status failure as a log line shows it. The
// cause can quote the poller's response body, so only a transport or context
// error is kept.
func loggedStatusError(err error) string {
	var unavailable *PollerUnavailableError
	if !errors.As(err, &unavailable) {
		return err.Error()
	}
	shown := &PollerUnavailableError{Device: unavailable.Device}
	var transport *url.Error
	switch {
	case errors.As(err, &transport):
		shown.Err = transport
	case errors.Is(err, context.DeadlineExceeded):
		shown.Err = context.DeadlineExceeded
	case errors.Is(err, context.Canceled):
		shown.Err = context.Canceled
	}
	return shown.Error()
}

// handleGetDeviceStatus handles GET /api/devices/{id}/status
// Fetches device status from the main poller service
func (s *Server) handleGetDeviceStatus(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	idStr := vars["id"]

	// Parse device ID
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		http.Error(w, "invalid device ID", http.StatusBadRequest)
		return
	}

	// Get device from storage to retrieve the name
	device, err := s.storage.GetDevice(r.Context(), id)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			http.Error(w, "device not found", http.StatusNotFound)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	status, err := s.deviceStatus(r.Context(), device.Name)
	if err != nil {
		writeDeviceStatusError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, status)
}

// handleGetDeviceStatusByName handles GET /api/devices/status/{name}
// Alternative endpoint to fetch status by device name
func (s *Server) handleGetDeviceStatusByName(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)

	status, err := s.deviceStatus(r.Context(), vars["name"])
	if err != nil {
		writeDeviceStatusError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, status)
}
