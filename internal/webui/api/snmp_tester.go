package api

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/mux"
	"github.com/gosnmp/gosnmp"

	"github.com/jeremyhahn/go-netmon/internal/snmp"
	"github.com/jeremyhahn/go-netmon/internal/snmppolicy"
	"github.com/jeremyhahn/go-netmon/internal/webui/storage"
)

// SNMPTestRequest represents the request body for SNMP test
type SNMPTestRequest struct {
	Address     string `json:"address"`
	SNMPVersion string `json:"snmp_version"`
	Community   string `json:"community,omitempty"`
	Port        int    `json:"port,omitempty"`
	Timeout     int    `json:"timeout,omitempty"` // seconds

	Username     string `json:"username,omitempty"`
	AuthProtocol string `json:"auth_protocol,omitempty"`
	AuthPassword string `json:"auth_password,omitempty"`
	PrivProtocol string `json:"priv_protocol,omitempty"`
	PrivPassword string `json:"priv_password,omitempty"`
}

// SNMPTestResult represents a single OID result
type SNMPTestResult struct {
	OID   string `json:"oid"`
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value"`
}

// SNMPTestResponse represents the response from SNMP test
type SNMPTestResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`

	// Device and Address say which box the result is about. A failure that
	// does not name its subject is not actionable, and this response is what
	// the CLI renders when a probe fails.
	Device  string `json:"device,omitempty"`
	Address string `json:"address,omitempty"`

	Duration string           `json:"duration"`
	Results  []SNMPTestResult `json:"results,omitempty"`
	Error    string           `json:"error,omitempty"`

	// TimedOut says the device stayed silent for the whole budget, and
	// Rejected says the server refused the request before sending anything.
	// They are what separates "your input is wrong" from "that box is down".
	TimedOut bool `json:"timed_out,omitempty"`
	Rejected bool `json:"rejected,omitempty"`

	SysDescr    string `json:"sys_descr,omitempty"`
	SysName     string `json:"sys_name,omitempty"`
	SysUpTime   string `json:"sys_uptime,omitempty"`
	SysContact  string `json:"sys_contact,omitempty"`
	SysLocation string `json:"sys_location,omitempty"`
}

// systemObjects are the objects a test reads, each with the response field that repeats its value.
var systemObjects = []struct {
	oid, name string
	field     func(*SNMPTestResponse) *string
}{
	{"1.3.6.1.2.1.1.1.0", "sysDescr", func(r *SNMPTestResponse) *string { return &r.SysDescr }},
	{"1.3.6.1.2.1.1.3.0", "sysUpTime", func(r *SNMPTestResponse) *string { return &r.SysUpTime }},
	{"1.3.6.1.2.1.1.4.0", "sysContact", func(r *SNMPTestResponse) *string { return &r.SysContact }},
	{"1.3.6.1.2.1.1.5.0", "sysName", func(r *SNMPTestResponse) *string { return &r.SysName }},
	{"1.3.6.1.2.1.1.6.0", "sysLocation", func(r *SNMPTestResponse) *string { return &r.SysLocation }},
}

// handleTestSNMPConnection handles POST /api/devices/{id}/test-snmp
func (s *Server) handleTestSNMPConnection(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	idStr := vars["id"]

	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		http.Error(w, "invalid device ID", http.StatusBadRequest)
		return
	}

	// Get device from storage
	device, err := s.storage.GetDevice(r.Context(), id)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			http.Error(w, "device not found", http.StatusNotFound)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// probeForDevice honors the device's own port. This used to pass
	// defaultSNMPPort unconditionally, so a device configured on any other port
	// was tested against 161 and reported unreachable while polling fine.
	response := s.performSNMPTest(r.Context(), probeForDevice(device))
	respondJSON(w, statusForProbe(response), response)
}

// handleTestSNMPDirect handles POST /api/snmp/test - Test SNMP without saved device
func (s *Server) handleTestSNMPDirect(w http.ResponseWriter, r *http.Request) {
	var req SNMPTestRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body: "+err.Error(), http.StatusBadRequest)
		return
	}

	if req.Address == "" {
		http.Error(w, "address is required", http.StatusBadRequest)
		return
	}

	if req.SNMPVersion == "" {
		req.SNMPVersion = "v2c"
	}

	if req.Port == 0 {
		req.Port = defaultSNMPPort
	}

	probe := probeForRequest(req)
	probe.Timeout = req.Timeout
	response := s.performSNMPTest(r.Context(), probe)
	respondJSON(w, statusForProbe(response), response)
}

// statusForProbe maps a probe result to its HTTP status: silent device 504, refused request 400.
func statusForProbe(resp *SNMPTestResponse) int {
	switch {
	case resp.Success:
		return http.StatusOK
	case resp.Rejected:
		return http.StatusBadRequest
	case resp.TimedOut:
		return http.StatusGatewayTimeout
	default:
		return http.StatusBadGateway
	}
}

// defaultSNMPPort is the port a probe uses when the caller names none.
const defaultSNMPPort = 161

// snmpProbe describes one connectivity test.
type snmpProbe struct {
	Device      string // name as the operator knows it; empty for an ad-hoc address
	Address     string // host, optionally with a port
	SNMPVersion string
	Community   string
	Port        int

	// SNMPv3. Testing a v3 device is the case that most needs a test: a
	// community string is either right or wrong, but v3 has a user, two
	// protocols and two passphrases, and the failure for every wrong
	// combination looks the same from the poller.
	Username     string
	AuthProtocol string
	AuthPassword string
	PrivProtocol string
	PrivPassword string

	// Timeout limits a connectivity test, in seconds; zero is the server's own limit. A walk ignores it.
	Timeout int
}

// limits returns how long the whole test may take and how long one attempt may, short enough for SNMPProbeAttempts to fit.
func (p snmpProbe) limits() (budget, attempt time.Duration, err error) {
	if p.Timeout < 0 {
		return 0, 0, &SNMPRequestError{
			Field:  "timeout",
			Value:  strconv.Itoa(p.Timeout),
			Reason: "must not be negative",
		}
	}
	budget = SNMPProbeBudget
	// Compared in seconds, because a large value overflows a Duration.
	if p.Timeout > 0 && p.Timeout < int(SNMPProbeBudget/time.Second) {
		budget = time.Duration(p.Timeout) * time.Second
	}
	return budget, min(SNMPProbeTimeout, budget/SNMPProbeAttempts), nil
}

// connection turns a probe into a configured, unconnected gosnmp session carrying ctx; every server-side SNMP operation uses it.
func (p snmpProbe) connection(ctx context.Context) (*gosnmp.GoSNMP, error) {
	// A port in the address wins over the field, which is how a caller names a
	// device listening somewhere other than 161.
	host := p.Address
	port := p.Port
	if h, parsed, err := net.SplitHostPort(p.Address); err == nil {
		host = h
		if parsedPort, err := strconv.Atoi(parsed); err == nil {
			port = parsedPort
		}
	}
	if port == 0 {
		port = defaultSNMPPort
	}

	// Both the request field and the parsed address are caller-supplied. Without
	// this check the conversion below would silently wrap and reach a different
	// port than the one asked for.
	if port < 1 || port > math.MaxUint16 {
		return nil, &SNMPRequestError{
			Field:  "port",
			Value:  strconv.Itoa(port),
			Reason: "must be between 1 and " + strconv.Itoa(math.MaxUint16),
		}
	}

	if err := snmppolicy.Check(p.SNMPVersion, p.AuthProtocol, p.PrivProtocol); err != nil {
		return nil, err
	}

	conn := &gosnmp.GoSNMP{
		Target:    host,
		Port:      uint16(port), // #nosec G115 -- range checked above
		Transport: "udp",
		Timeout:   SNMPProbeTimeout,
		Retries:   SNMPProbeRetries,
		Context:   ctx,
	}

	switch strings.ToLower(p.SNMPVersion) {
	case "v2c", "2c":
		conn.Version = gosnmp.Version2c
		conn.Community = p.Community
	case "v1", "1":
		conn.Version = gosnmp.Version1
		conn.Community = p.Community
	case "v3", "3":
		if err := snmp.ConfigureV3(conn, snmp.V3Credentials{
			Username:     p.Username,
			AuthProtocol: p.AuthProtocol,
			AuthPassword: p.AuthPassword,
			PrivProtocol: p.PrivProtocol,
			PrivPassword: p.PrivPassword,
		}); err != nil {
			return nil, err
		}
	default:
		return nil, &SNMPRequestError{
			Field:  "snmp_version",
			Value:  p.SNMPVersion,
			Reason: "want v1, v2c or v3",
		}
	}

	return conn, nil
}

// probeForDevice describes a stored device, so every endpoint that reaches a
// registered device does it with the same credentials in the same order.
func probeForDevice(device *storage.Device) snmpProbe {
	port := device.Port
	if port == 0 {
		port = defaultSNMPPort
	}
	return snmpProbe{
		Device:       device.Name,
		Address:      device.Address,
		SNMPVersion:  device.SNMPVersion,
		Community:    device.Community,
		Port:         port,
		Username:     device.Username,
		AuthProtocol: device.AuthProtocol,
		AuthPassword: device.AuthPassword,
		PrivProtocol: device.PrivProtocol,
		PrivPassword: device.PrivPassword,
	}
}

// probeForRequest describes the device a request names. The caller applies its route's defaults and limits.
func probeForRequest(req SNMPTestRequest) snmpProbe {
	return snmpProbe{
		Address:      req.Address,
		SNMPVersion:  req.SNMPVersion,
		Community:    req.Community,
		Port:         req.Port,
		Username:     req.Username,
		AuthProtocol: req.AuthProtocol,
		AuthPassword: req.AuthPassword,
		PrivProtocol: req.PrivProtocol,
		PrivPassword: req.PrivPassword,
	}
}

// performSNMPTest probes a device's system group within the probe's limits, which bound the whole retry sequence.
func (s *Server) performSNMPTest(ctx context.Context, probe snmpProbe) *SNMPTestResponse {
	startTime := time.Now()

	budget, attempt, err := probe.limits()
	if err != nil {
		return probe.reject(startTime, err)
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	snmpConn, err := probe.connection(ctx)
	if err != nil {
		return probe.reject(startTime, err)
	}
	snmpConn.Timeout = attempt

	// Connect
	if connectErr := snmpConn.Connect(); connectErr != nil {
		// A probe that is canceled or out of budget is classified the same here as during the GET.
		if ctx.Err() != nil {
			return probe.timeout(startTime, &SNMPUnreachableError{
				Device: probe.Device, Address: probe.Address, Budget: budget, Err: connectErr,
			})
		}
		return probe.fail(startTime, &SNMPProbeError{
			Device: probe.Device, Address: probe.Address, Reason: "connect failed", Err: connectErr,
		})
	}
	// The probe is finished by the time this runs; a close error says nothing
	// about the result being reported.
	defer func() { _ = snmpConn.Conn.Close() }()

	// Perform SNMP GET for system OIDs
	oids := make([]string, 0, len(systemObjects))
	for _, object := range systemObjects {
		oids = append(oids, object.oid)
	}
	result, err := snmpConn.Get(oids)
	if err != nil {
		if isProbeTimeout(ctx, err) {
			return probe.timeout(startTime, &SNMPUnreachableError{
				Device: probe.Device, Address: probe.Address, Budget: budget, Err: err,
			})
		}
		return probe.fail(startTime, &SNMPProbeError{
			Device: probe.Device, Address: probe.Address, Reason: "SNMP GET failed", Err: err,
		})
	}

	// Parse results
	response := &SNMPTestResponse{
		Success:  true,
		Message:  "SNMP connection successful",
		Device:   probe.Device,
		Address:  probe.Address,
		Duration: time.Since(startTime).String(),
		Results:  make([]SNMPTestResult, 0),
	}

	for _, variable := range result.Variables {
		oidStr := strings.TrimPrefix(variable.Name, ".")

		name := oidStr
		value := formatSNMPValue(variable)
		for _, object := range systemObjects {
			if object.oid == oidStr {
				name = object.name
				*object.field(response) = value
			}
		}
		typeStr := getSNMPTypeName(variable.Type)

		response.Results = append(response.Results, SNMPTestResult{
			OID:   oidStr,
			Name:  name,
			Type:  typeStr,
			Value: value,
		})
	}

	s.log().DebugContext(ctx, "SNMP probe succeeded",
		"device", probe.Device, "host", snmpConn.Target, "port", snmpConn.Port,
		"sys_name", response.SysName)

	return response
}

// isProbeTimeout reports whether err means the device stayed silent, per internal/snmp or the budget deadline.
func isProbeTimeout(ctx context.Context, err error) bool {
	return ctx.Err() != nil || snmp.TimedOut(err)
}

// reject reports a probe the server refused before sending anything.
func (p snmpProbe) reject(start time.Time, err error) *SNMPTestResponse {
	resp := p.failure(start, err)
	resp.Rejected = true
	return resp
}

// timeout reports a device that stayed silent for the whole budget.
func (p snmpProbe) timeout(start time.Time, err error) *SNMPTestResponse {
	resp := p.failure(start, err)
	resp.TimedOut = true
	return resp
}

// fail reports a probe that failed for a reason other than silence.
func (p snmpProbe) fail(start time.Time, err error) *SNMPTestResponse {
	return p.failure(start, err)
}

// failure builds the structured negative result shared by every failure path.
func (p snmpProbe) failure(start time.Time, err error) *SNMPTestResponse {
	return &SNMPTestResponse{
		Success:  false,
		Message:  "SNMP connection test failed",
		Device:   p.Device,
		Address:  p.Address,
		Duration: time.Since(start).String(),
		Error:    err.Error(),
	}
}

// formatSNMPValue converts SNMP value to string
func formatSNMPValue(pdu gosnmp.SnmpPDU) string {
	switch pdu.Type {
	case gosnmp.OctetString:
		return string(pdu.Value.([]byte))
	case gosnmp.Integer:
		return fmt.Sprintf("%d", pdu.Value.(int))
	case gosnmp.Counter32:
		return fmt.Sprintf("%d", pdu.Value.(uint))
	case gosnmp.Counter64:
		return fmt.Sprintf("%d", pdu.Value.(uint64))
	case gosnmp.Gauge32:
		return fmt.Sprintf("%d", pdu.Value.(uint))
	case gosnmp.TimeTicks:
		ticks := pdu.Value.(uint32)
		// Convert ticks to human-readable duration
		seconds := ticks / 100
		days := seconds / 86400
		hours := (seconds % 86400) / 3600
		minutes := (seconds % 3600) / 60
		secs := seconds % 60
		return fmt.Sprintf("%d days, %02d:%02d:%02d", days, hours, minutes, secs)
	case gosnmp.ObjectIdentifier:
		return pdu.Value.(string)
	case gosnmp.IPAddress:
		return pdu.Value.(string)
	case gosnmp.NoSuchObject, gosnmp.NoSuchInstance:
		return "No such object/instance"
	case gosnmp.Null:
		return "null"
	default:
		return fmt.Sprintf("%v", pdu.Value)
	}
}

// getSNMPTypeName returns human-readable type name
func getSNMPTypeName(t gosnmp.Asn1BER) string {
	switch t {
	case gosnmp.OctetString:
		return "OctetString"
	case gosnmp.Integer:
		return "Integer"
	case gosnmp.Counter32:
		return "Counter32"
	case gosnmp.Counter64:
		return "Counter64"
	case gosnmp.Gauge32:
		return "Gauge32"
	case gosnmp.TimeTicks:
		return "TimeTicks"
	case gosnmp.ObjectIdentifier:
		return "OID"
	case gosnmp.IPAddress:
		return "IPAddress"
	case gosnmp.NoSuchObject:
		return "NoSuchObject"
	case gosnmp.NoSuchInstance:
		return "NoSuchInstance"
	case gosnmp.Null:
		return "Null"
	default:
		return fmt.Sprintf("Type(%d)", t)
	}
}
