//go:build !fips

package snmp

import (
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"github.com/jeremyhahn/go-netmon/internal/config"
)

func TestNewClient_ValidSNMPv2c(t *testing.T) {
	device := &config.Device{
		Name:        "test-device",
		Address:     "203.0.113.1",
		SNMPVersion: "2c",
		Community:   "public",
		Enabled:     true,
	}

	client, err := NewClient(device, 10*time.Second, 3)
	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}

	if client == nil {
		t.Fatal("Expected client to be created")
	}

	if client.device == device || client.device.Name != device.Name {
		t.Error("Client should keep its own copy of the input device")
	}

	if client.conn.Version != gosnmp.Version2c {
		t.Errorf("Expected Version2c, got %v", client.conn.Version)
	}

	// The community is sealed: it is on neither the connection nor the
	// client's device between requests, and the caller's device is untouched.
	if client.conn.Community != "" || client.device.Community != "" {
		t.Error("community held in the clear by the client")
	}
	if !client.creds.hasCommunity() {
		t.Error("community was not sealed")
	}
	if device.Community != "public" {
		t.Errorf("caller's device was modified: community %q", device.Community)
	}
}
