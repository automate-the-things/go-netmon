package api

import (
	"encoding/json"
	"math"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// directTestBody is the POST /api/snmp/test body for a device at address with a timeout in seconds.
func directTestBody(t *testing.T, address string, timeout int) string {
	t.Helper()

	device := pollableDevice("", address)
	body, err := json.Marshal(SNMPTestRequest{
		Address: address, SNMPVersion: device.SNMPVersion, Community: device.Community, Timeout: timeout,
		Username: device.Username, AuthProtocol: device.AuthProtocol, AuthPassword: device.AuthPassword,
		PrivProtocol: device.PrivProtocol, PrivPassword: device.PrivPassword,
	})
	if err != nil {
		t.Fatalf("encode body: %v", err)
	}
	return string(body)
}

// TestSNMPTestTimeoutLimitsTheProbe: a silent device is given up on after the caller's timeout, with every attempt made inside it.
func TestSNMPTestTimeoutLimitsTheProbe(t *testing.T) {
	t.Parallel()

	agent, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("bind agent: %v", err)
	}
	t.Cleanup(func() { _ = agent.Close() })
	var asked atomic.Int64
	go func() {
		buf := make([]byte, 65535)
		for {
			if _, _, err := agent.ReadFrom(buf); err != nil {
				return
			}
			asked.Add(1)
		}
	}()

	s := newTestServer(t)
	started := time.Now()
	rec := do(t, s, http.MethodPost, "/api/snmp/test", directTestBody(t, agent.LocalAddr().String(), 1))
	elapsed := time.Since(started)

	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d, want 504 (body %q)", rec.Code, rec.Body.String())
	}
	// One attempt at the default timing already takes longer than this.
	if elapsed >= SNMPProbeTimeout {
		t.Errorf("a 1 s timeout took %v", elapsed)
	}
	if got := asked.Load(); got != SNMPProbeAttempts {
		t.Errorf("the device was asked %d times, want %d", got, SNMPProbeAttempts)
	}
	if !strings.Contains(rec.Body.String(), "did not answer within 1s") {
		t.Errorf("body = %q, want it to state the 1s limit", rec.Body.String())
	}
}

func TestSNMPTestRefusesANegativeTimeout(t *testing.T) {
	s := newTestServer(t)
	rec := do(t, s, http.MethodPost, "/api/snmp/test", directTestBody(t, "127.0.0.1", -1))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %q)", rec.Code, rec.Body.String())
	}

	var resp SNMPTestResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("body is not the structured result (%q): %v", rec.Body.String(), err)
	}
	if !resp.Rejected || !strings.Contains(resp.Error, `invalid timeout "-1"`) {
		t.Errorf("result = %+v, want a rejection that names the timeout", resp)
	}
}

func TestProbeLimits(t *testing.T) {
	tests := []struct {
		name            string
		seconds         int
		budget, attempt time.Duration
	}{
		{"none keeps the server's timing", 0, SNMPProbeBudget, SNMPProbeTimeout},
		{"shorter than the attempts shortens them", 3, 3 * time.Second, time.Second},
		{"long enough for the attempts keeps them", 7, 7 * time.Second, SNMPProbeTimeout},
		{"the server's limit", 8, SNMPProbeBudget, SNMPProbeTimeout},
		{"above the server's limit", 10, SNMPProbeBudget, SNMPProbeTimeout},
		{"too large for a duration", math.MaxInt, SNMPProbeBudget, SNMPProbeTimeout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			budget, attempt, err := snmpProbe{Timeout: tt.seconds}.limits()
			if err != nil || budget != tt.budget || attempt != tt.attempt {
				t.Errorf("limits() = %v, %v, %v; want %v, %v", budget, attempt, err, tt.budget, tt.attempt)
			}
		})
	}
}

// TestAWalkIgnoresTheTestTimeout: a walk shares the request body and keeps its own limits.
func TestAWalkIgnoresTheTestTimeout(t *testing.T) {
	s := newTestServer(t)
	agent := walkAgent(t, 3)

	var body map[string]any
	if err := json.Unmarshal([]byte(directWalkBody(t, agent.Addr(), walkRoot, 10)), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	body["timeout"] = -1
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("encode body: %v", err)
	}

	status, walk := serveWalk(t, s, http.MethodPost, "/api/snmp/walk", string(encoded))
	if status != http.StatusOK || walk.Count != 3 {
		t.Errorf("status %d, count %d (error %q); want 200 with 3 objects", status, walk.Count, walk.Error)
	}
}
