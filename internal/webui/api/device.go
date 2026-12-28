package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/gorilla/mux"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/snmppolicy"
	"github.com/jeremyhahn/go-netmon/internal/webui/storage"
)

// nameLocks lets one request at a time change a device name in storage and in the poller. The zero value is ready to use.
type nameLocks struct {
	mu   sync.Mutex
	held map[string]chan struct{} // closed when the name is released

	// undetached holds the names a rename gave up while the poller may still poll the renamed device under them.
	undetached map[string]struct{}
}

// lock waits for name until ctx is done.
func (l *nameLocks) lock(ctx context.Context, name string) error {
	for {
		l.mu.Lock()
		released, taken := l.held[name]
		if !taken {
			if l.held == nil {
				l.held = make(map[string]chan struct{})
			}
			l.held[name] = make(chan struct{})
			l.mu.Unlock()
			return nil
		}
		l.mu.Unlock()

		select {
		case <-released:
		case <-ctx.Done():
			return &DeviceBusyError{Device: name, Err: ctx.Err()}
		}
	}
}

// unlock releases names the caller has locked.
func (l *nameLocks) unlock(names ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, name := range names {
		close(l.held[name])
		delete(l.held, name)
	}
}

// markUndetached records that the poller may still poll another device under name.
func (l *nameLocks) markUndetached(name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.undetached == nil {
		l.undetached = make(map[string]struct{})
	}
	l.undetached[name] = struct{}{}
}

// takeUndetached reports whether name was marked and clears the mark.
func (l *nameLocks) takeUndetached(name string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, marked := l.undetached[name]
	delete(l.undetached, name)
	return marked
}

// DeviceBusyError reports a device write given up, with nothing changed, because another one held the name.
type DeviceBusyError struct {
	Device string
	Err    error
}

func (e *DeviceBusyError) Error() string {
	return "device " + strconv.Quote(e.Device) + " is being changed by another request: " + e.Err.Error()
}

func (e *DeviceBusyError) Unwrap() error { return e.Err }

// lockNewDevice locks the name of a device about to be created, waiting as long as lockDevice does.
func (s *Server) lockNewDevice(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(ctx, PollerSyncBudget)
	defer cancel()
	return s.deviceNames.lock(ctx, name)
}

// pollerContext is for telling the poller about a saved change: a client that goes away does not stop it, deadline does.
func pollerContext(ctx context.Context, deadline time.Time) (context.Context, context.CancelFunc) {
	return context.WithDeadline(context.WithoutCancel(ctx), deadline)
}

// lockDevice locks the name of a stored device, and newName unless it is empty, and returns the device and the locked names.
// It waits no longer than PollerSyncBudget, which leaves the rest of HandlerBudget to the poller.
func (s *Server) lockDevice(ctx context.Context, id int64, newName string) (*storage.Device, []string, error) {
	ctx, cancel := context.WithTimeout(ctx, PollerSyncBudget)
	defer cancel()

	for {
		seen, err := s.storage.GetDevice(ctx, id)
		if err != nil {
			return nil, nil, err
		}

		// Sorted, so that two renames that want each other's name cannot block each other.
		names := []string{seen.Name}
		if newName != "" && newName != seen.Name {
			names = append(names, newName)
			slices.Sort(names)
		}
		for i, name := range names {
			if err = s.deviceNames.lock(ctx, name); err != nil {
				s.deviceNames.unlock(names[:i]...)
				return nil, nil, err
			}
		}

		// The device may have been renamed or deleted before its name was locked.
		device, err := s.storage.GetDevice(ctx, id)
		if err == nil && device.Name == seen.Name {
			// A record from before the version was checked may spell it in a way the poller refuses.
			if version, versionErr := storage.ParseSNMPVersion(device.SNMPVersion); versionErr == nil {
				device.SNMPVersion = version
			}
			return device, names, nil
		}
		s.deviceNames.unlock(names...)
		if err != nil {
			return nil, nil, err
		}
	}
}

// handleListDevices returns all devices
func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	devices, err := s.storage.ListDevices(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	respondJSON(w, http.StatusOK, map[string]interface{}{
		"devices": newDeviceViews(devices, s.polling()),
	})
}

// handleCreateDevice creates a new device
func (s *Server) handleCreateDevice(w http.ResponseWriter, r *http.Request) {
	req, err := decodeDeviceWrite(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	device, err := mergeDeviceWrite(nil, req)
	if err != nil {
		writeDeviceWriteError(w, err)
		return
	}

	deadline := time.Now().Add(HandlerBudget)
	if err := s.lockNewDevice(r.Context(), device.Name); err != nil {
		writeDeviceWriteError(w, err)
		return
	}
	defer s.deviceNames.unlock(device.Name)

	// Save device to storage
	if err := s.storage.CreateDevice(r.Context(), &device); err != nil {
		writeDeviceWriteError(w, err)
		return
	}

	ctx, cancel := pollerContext(r.Context(), deadline)
	defer cancel()
	s.pushDevice(ctx, &device, "register device with poller", s.pushForNewDevice(device.Name))

	respondJSON(w, http.StatusCreated, newDeviceView(device, s.polling()))
}

// handleGetDevice retrieves a device by ID
func (s *Server) handleGetDevice(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id, err := strconv.ParseInt(vars["id"], 10, 64)
	if err != nil {
		http.Error(w, "invalid device ID", http.StatusBadRequest)
		return
	}

	device, err := s.storage.GetDevice(r.Context(), id)
	if errors.Is(err, storage.ErrDeviceNotFound) {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	respondJSON(w, http.StatusOK, newDeviceView(*device, s.polling()))
}

// handleUpdateDevice updates an existing device
func (s *Server) handleUpdateDevice(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id, err := strconv.ParseInt(vars["id"], 10, 64)
	if err != nil {
		http.Error(w, "invalid device ID", http.StatusBadRequest)
		return
	}

	req, err := decodeDeviceWrite(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	// A device this build does not permit is refused for that reason, before
	// anything is asked of the caller's credentials.
	if err = snmppolicy.Check(req.SNMPVersion, req.AuthProtocol, req.PrivProtocol); err != nil {
		writeDeviceWriteError(w, err)
		return
	}

	deadline := time.Now().Add(HandlerBudget)
	stored, locked, err := s.lockDevice(r.Context(), id, req.Name)
	if err != nil {
		writeDeviceWriteError(w, err)
		return
	}
	defer func() { s.deviceNames.unlock(locked...) }()
	device, err := mergeDeviceWrite(stored, req)
	if err != nil {
		writeDeviceWriteError(w, err)
		return
	}

	// Update device in storage
	if err := s.storage.UpdateDevice(r.Context(), &device); err != nil {
		writeDeviceWriteError(w, err)
		return
	}

	// The wait for the names and both poller calls share one budget, so a silent poller cannot outlast the response.
	ctx, cancel := pollerContext(r.Context(), deadline)
	defer cancel()
	if stored.Name != device.Name {
		// The poller knows a device by its name. The removal leaves the push time for one full call, however long the names took.
		detachCtx, cancelDetach := context.WithDeadline(ctx, deadline.Add(-PollerRequestTimeout))
		err := s.detachFromPoller(detachCtx, stored.Name, true)
		cancelDetach()
		if err != nil {
			s.deviceNames.markUndetached(stored.Name)
			log.Printf("Warning: %v", err)
		}
		// The old name is done with, so a device waiting for it need not wait for the push too.
		s.deviceNames.unlock(stored.Name)
		locked = []string{device.Name}
	}
	s.pushDevice(ctx, &device, "update device in poller", PollerClient.UpdateDevice)

	respondJSON(w, http.StatusOK, newDeviceView(device, s.polling()))
}

// pollerPush is the poller call that sends a device: PollerClient.RegisterDevice or PollerClient.UpdateDevice.
type pollerPush func(PollerClient, context.Context, *storage.Device, []string, map[string]config.ModuleFilter) error

// pushForNewDevice returns the call that starts polling a device just created under name, which the caller has locked.
func (s *Server) pushForNewDevice(name string) pollerPush {
	if s.deviceNames.takeUndetached(name) {
		// The poller would refuse a registration and go on polling the renamed device; an update replaces it.
		return PollerClient.UpdateDevice
	}
	return PollerClient.RegisterDevice
}

// pushDevice sends a saved device and its modules to the poller with push, within PollerSyncBudget. A failure is only logged: the device is saved.
func (s *Server) pushDevice(
	ctx context.Context, device *storage.Device, action string,
	push pollerPush,
) {
	if s.pollerClient == nil {
		return
	}

	ctx, cancel := context.WithTimeout(ctx, PollerSyncBudget)
	defer cancel()

	modules, err := s.getDeviceModules(ctx, device.ID)
	if err != nil {
		log.Printf("Warning: failed to get device modules: %v", err)
		modules = moduleSelection{}
	}

	if err := push(s.pollerClient, ctx, device, modules.Modules, modules.Filters); err != nil {
		log.Printf("Warning: failed to %s: %v", action, err)
	}
}

// writeDeviceWriteError answers 400 for a rejected poll interval, a device this
// build does not permit or a move without credentials, 503 for a name another
// request held for too long, 500 otherwise.
func writeDeviceWriteError(w http.ResponseWriter, err error) {
	var busy *DeviceBusyError
	if errors.As(err, &busy) {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	var invalidInterval *storage.InvalidPollIntervalError
	var refused *snmppolicy.RefusedError
	var credentialRequired *CredentialRequiredError
	if errors.As(err, &invalidInterval) || errors.As(err, &refused) || errors.As(err, &credentialRequired) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	http.Error(w, err.Error(), http.StatusInternalServerError)
}

// handleDeleteDevice detaches the device from the poller first and deletes the record only once the poller confirms; a delete fails while the poller is unreachable.
func (s *Server) handleDeleteDevice(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id, err := strconv.ParseInt(vars["id"], 10, 64)
	if err != nil {
		http.Error(w, "invalid device ID", http.StatusBadRequest)
		return
	}

	// The name is read first because the poller is addressed by name, and
	// storage is the only thing that knows it.
	device, locked, err := s.lockDevice(r.Context(), id, "")
	if err != nil {
		writeDeviceWriteError(w, err)
		return
	}
	defer s.deviceNames.unlock(locked...)

	// Stop the polling before touching the record. A failure here deletes
	// nothing, which is the point: the device stays whole rather than half.
	if err := s.detachFromPoller(r.Context(), device.Name, false); err != nil {
		s.log().WarnContext(r.Context(), "a device was not deleted because the poller is still polling it",
			"device", device.Name, "error", err)
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}

	if err := s.storage.DeleteDevice(r.Context(), id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// detachFromPoller stops the poller polling a device within PollerSyncBudget; no poller, or a 404 from it, counts as detached. renamed says the request is a rename, for the error text.
func (s *Server) detachFromPoller(ctx context.Context, name string, renamed bool) error {
	if s.pollerClient == nil {
		return nil
	}

	callCtx, cancel := context.WithTimeout(ctx, PollerSyncBudget)
	defer cancel()

	if err := s.pollerClient.RemoveDevice(callCtx, name); err != nil {
		return &PollerDetachError{Device: name, Renamed: renamed, Err: err}
	}
	return nil
}

// handleGetDeviceMIBs returns a device's MIBs with their direct and effective assignments.
func (s *Server) handleGetDeviceMIBs(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id, err := strconv.ParseInt(vars["id"], 10, 64)
	if err != nil {
		http.Error(w, "invalid device ID", http.StatusBadRequest)
		return
	}

	directMIBs, allMIBs, err := s.storage.GetDeviceMIBsSeparated(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	assignments, err := s.loadDeviceAssignments(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	respondJSON(w, http.StatusOK, map[string]interface{}{
		"direct_mibs": mibAssignmentViews(directMIBs, assignments.directAssignment),
		"all_mibs":    mibAssignmentViews(allMIBs, assignments.effective),
	})
}

// handleAssignMIBToDevice assigns a MIB to a device
func (s *Server) handleAssignMIBToDevice(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	deviceID, err := strconv.ParseInt(vars["id"], 10, 64)
	if err != nil {
		http.Error(w, "invalid device ID", http.StatusBadRequest)
		return
	}

	var req struct {
		MibID int64 `json:"mib_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body: "+err.Error(), http.StatusBadRequest)
		return
	}

	if req.MibID == 0 {
		http.Error(w, "mib_id is required", http.StatusBadRequest)
		return
	}

	if err := s.storage.AssignMIBToDevice(r.Context(), deviceID, req.MibID); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	s.syncDeviceWithPoller(r.Context(), deviceID, "MIB assignment")

	respondJSON(w, http.StatusOK, s.describeAssignment(r.Context(), deviceID, req.MibID))
}

// MIBAssignmentResult is what an assignment will produce, reported back to whoever
// made it.
//
// The assignment used to answer 204, which is honest about the storage write
// and silent about the outcome. A module can be assigned successfully and yield
// nothing — ATEN-PRODUCTS-MIB is six OBJECT IDENTIFIER registrations, so the
// only symptom was an empty dashboard some minutes later, with no way to tell a
// module that produces nothing from one that has not been polled yet.
type MIBAssignmentResult struct {
	MIB    string `json:"mib"`
	Device string `json:"device"`

	// Objects, Pollable and Unresolved describe the module as stored.
	Objects    int `json:"objects"`
	Pollable   int `json:"pollable"`
	Unresolved int `json:"unresolved"`

	// Series is what the cost estimator expects the assignment to add.
	Series int `json:"series"`

	// Warning is empty when the module will produce data.
	Warning string `json:"warning,omitempty"`
}

// describeAssignment reports what was just assigned; it cannot fail the assignment.
func (s *Server) describeAssignment(ctx context.Context, deviceID, mibID int64) MIBAssignmentResult {
	assignment := MIBAssignmentResult{}

	device, err := s.storage.GetDevice(ctx, deviceID)
	if err != nil || device == nil {
		return assignment
	}
	assignment.Device = device.Name

	stored, err := s.storage.GetMIB(ctx, mibID)
	if err != nil || stored == nil {
		return assignment
	}
	assignment.MIB = stored.Name

	// One read of the module serves both the pollability check and the cost
	// estimate; estimateObjectSeries exists for exactly this.
	objects, err := s.moduleOIDs(stored.Name)
	if err != nil {
		log.Printf("Cannot describe assignment of %s to %s: %v", stored.Name, device.Name, err)
		return assignment
	}

	pollability := assessPollability(stored.Name, objects)
	assignment.Objects = pollability.Objects
	assignment.Pollable = pollability.Pollable
	assignment.Unresolved = pollability.Unresolved
	assignment.Warning = pollability.Warning

	if estimate := s.estimateObjectSeries(ctx, device.Name, stored.Name, objects); estimate != nil {
		assignment.Series = estimate.Series
	}

	return assignment
}

// handleRemoveMIBFromDevice removes a MIB from a device
func (s *Server) handleRemoveMIBFromDevice(w http.ResponseWriter, r *http.Request) {
	s.editDeviceLink(w, r, "id", "mibId", "MIB", "MIB removal", s.storage.RemoveMIBFromDevice)
}

// handleAssignProfileToDevice assigns a profile to a device
func (s *Server) handleAssignProfileToDevice(w http.ResponseWriter, r *http.Request) {
	s.editDeviceLink(w, r, "deviceId", "profileId", "profile", "profile assignment",
		s.storage.AssignProfileToDevice)
}

// handleRemoveProfileFromDevice removes a profile from a device
func (s *Server) handleRemoveProfileFromDevice(w http.ResponseWriter, r *http.Request) {
	s.editDeviceLink(w, r, "deviceId", "profileId", "profile", "profile removal",
		s.storage.RemoveProfileFromDevice)
}

// handleGetDeviceProfiles retrieves all profiles assigned to a device
func (s *Server) handleGetDeviceProfiles(w http.ResponseWriter, r *http.Request) {
	listByPathID(w, r, "id", "device", "profiles", s.storage.GetDeviceProfiles)
}

// editDeviceLink applies op to a device's link with one related record and pushes the result to the poller.
func (s *Server) editDeviceLink(
	w http.ResponseWriter, r *http.Request,
	deviceVar, otherVar, otherLabel, reason string,
	op func(ctx context.Context, deviceID, otherID int64) error,
) {
	vars := mux.Vars(r)
	deviceID, err := strconv.ParseInt(vars[deviceVar], 10, 64)
	if err != nil {
		http.Error(w, "invalid device ID", http.StatusBadRequest)
		return
	}

	otherID, err := strconv.ParseInt(vars[otherVar], 10, 64)
	if err != nil {
		http.Error(w, "invalid "+otherLabel+" ID", http.StatusBadRequest)
		return
	}

	if err := op(r.Context(), deviceID, otherID); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	s.syncDeviceWithPoller(r.Context(), deviceID, reason)

	w.WriteHeader(http.StatusNoContent)
}

// listByPathID answers a route carrying one numeric path variable with a
// single-key JSON envelope. idLabel names the record in a 400 and key names the
// envelope field.
func listByPathID[T any](
	w http.ResponseWriter, r *http.Request,
	idVar, idLabel, key string,
	load func(ctx context.Context, id int64) ([]T, error),
) {
	id, err := strconv.ParseInt(mux.Vars(r)[idVar], 10, 64)
	if err != nil {
		http.Error(w, "invalid "+idLabel+" ID", http.StatusBadRequest)
		return
	}

	items, err := load(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	respondJSON(w, http.StatusOK, map[string]interface{}{key: items})
}

// syncDeviceWithPoller pushes a device's module set to the poller, best effort, within PollerSyncBudget.
func (s *Server) syncDeviceWithPoller(ctx context.Context, deviceID int64, reason string) {
	if s.pollerClient == nil {
		return
	}

	ctx, cancel := context.WithTimeout(ctx, PollerSyncBudget)
	defer cancel()

	device, locked, err := s.lockDevice(ctx, deviceID, "")
	if err != nil {
		log.Printf("Warning: failed to load device %d after %s: %v", deviceID, reason, err)
		return
	}
	defer s.deviceNames.unlock(locked...)

	modules, err := s.getDeviceModules(ctx, deviceID)
	if err != nil {
		log.Printf("Warning: failed to get modules for device %s after %s: %v", device.Name, reason, err)
		return
	}

	if err := s.pollerClient.UpdateDevice(ctx, device, modules.Modules, modules.Filters); err != nil {
		log.Printf("Warning: failed to update device %s in poller after %s: %v", device.Name, reason, err)
	}
}

// getDeviceModules returns the modules a device polls with their filters; disabled MIBs are left out.
func (s *Server) getDeviceModules(ctx context.Context, deviceID int64) (moduleSelection, error) {
	return s.resolveDeviceModules(ctx, deviceID)
}

// respondJSON writes a JSON response. The status line is already on the wire by
// the time the body is encoded, so an encoding failure can only be logged.
func respondJSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		log.Printf("api: encoding JSON response: %v", err)
	}
}
