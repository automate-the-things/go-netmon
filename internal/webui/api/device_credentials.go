package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jeremyhahn/go-netmon/internal/webui/storage"
)

// deviceWriteRequest is the body of a device create or update.
//
// It is the only place the device API carries a credential: a response states
// through DeviceView whether one is set, never its value.
type deviceWriteRequest struct {
	Name         string `json:"name"`
	Address      string `json:"address"`
	SNMPVersion  string `json:"snmp_version"`
	Port         int    `json:"port"`
	PollInterval *int   `json:"poll_interval"`

	// Enabled keeps the stored value when an update omits it.
	Enabled *bool `json:"enabled"`

	Username     string `json:"username"`
	AuthProtocol string `json:"auth_protocol"`
	PrivProtocol string `json:"priv_protocol"`

	// A credential that is absent or empty keeps the stored one.
	Community    *string `json:"community"`
	AuthPassword *string `json:"auth_password"`
	PrivPassword *string `json:"priv_password"`
}

// CredentialRequiredError refuses an update that changes the address or port of
// a device without carrying every credential the device uses. Keeping the stored
// ones would send them to a host the caller chose.
type CredentialRequiredError struct {
	// Fields are the request fields that are missing.
	Fields []string
}

func (e *CredentialRequiredError) Error() string {
	return "changing the address or port of a device requires its credentials: " +
		strings.Join(e.Fields, ", ") + " missing"
}

// decodeDeviceWrite reads a device write and checks the fields every write needs.
func decodeDeviceWrite(r *http.Request) (deviceWriteRequest, error) {
	var req deviceWriteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		return req, errors.New("invalid request body: " + err.Error())
	}

	switch {
	case req.Name == "":
		return req, errors.New("name is required")
	case req.Address == "":
		return req, errors.New("address is required")
	case req.SNMPVersion == "":
		return req, errors.New("snmp_version is required")
	}
	if err := storage.ValidatePollInterval(req.Name, req.PollInterval); err != nil {
		return req, err
	}

	// Every later rule sees the version as it is stored.
	version, err := storage.ParseSNMPVersion(req.SNMPVersion)
	if err != nil {
		return req, err
	}
	req.SNMPVersion = version
	return req, nil
}

// mergeDeviceWrite returns the record a write produces: the request, with the
// credentials it omits taken from the stored device. stored is nil on a create.
//
// Only the credentials the resulting device uses are kept, so a device that
// leaves SNMPv3 does not hold its passphrases for ever. It returns a
// *CredentialRequiredError when the device moves without its credentials.
func mergeDeviceWrite(stored *storage.Device, req deviceWriteRequest) (storage.Device, error) {
	device := storage.Device{
		Name:         req.Name,
		Address:      req.Address,
		SNMPVersion:  req.SNMPVersion,
		Port:         portOrDefault(req.Port),
		PollInterval: req.PollInterval,
		Enabled:      req.Enabled,
		Username:     req.Username,
		AuthProtocol: req.AuthProtocol,
		PrivProtocol: req.PrivProtocol,
	}

	var previous storage.Device
	moved := false
	if stored != nil {
		previous = *stored
		moved = device.Address != stored.Address || device.Port != portOrDefault(stored.Port)

		device.ID = stored.ID
		device.CreatedAt = stored.CreatedAt
		if device.Enabled == nil {
			device.Enabled = stored.Enabled
		}
	}

	v3 := isSNMPv3(req.SNMPVersion)
	var missing []string
	for _, credential := range []struct {
		field  string
		used   bool
		sent   *string
		stored string
		target *string
	}{
		{"community", !v3, req.Community, previous.Community, &device.Community},
		{
			"auth_password", v3 && namesProtocol(req.AuthProtocol),
			req.AuthPassword, previous.AuthPassword, &device.AuthPassword,
		},
		{
			"priv_password", v3 && namesProtocol(req.PrivProtocol),
			req.PrivPassword, previous.PrivPassword, &device.PrivPassword,
		},
	} {
		switch {
		case !credential.used:
		case credential.sent != nil && *credential.sent != "":
			*credential.target = *credential.sent
		case moved:
			missing = append(missing, credential.field)
		default:
			*credential.target = credential.stored
		}
	}
	if len(missing) > 0 {
		return storage.Device{}, &CredentialRequiredError{Fields: missing}
	}
	return device, nil
}

// portOrDefault is the port a device is polled on when port says none.
func portOrDefault(port int) int {
	if port == 0 {
		return storage.DefaultDevicePort
	}
	return port
}

// isSNMPv3 accepts both spellings of the version, "v3" and "3".
func isSNMPv3(version string) bool {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(version)), "v") == "3"
}

// namesProtocol reports whether an SNMPv3 protocol setting names a protocol:
// an empty one and "none" both mean that there is none.
func namesProtocol(protocol string) bool {
	protocol = strings.TrimSpace(protocol)
	return protocol != "" && !strings.EqualFold(protocol, "none")
}
