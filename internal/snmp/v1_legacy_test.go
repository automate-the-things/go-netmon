//go:build !fips

package snmp

import (
	"testing"

	"github.com/gosnmp/gosnmp"
)

// TestV1DeviceConnectsAndGets is the plain case: a v1 device answers a GET.
func TestV1DeviceConnectsAndGets(t *testing.T) {
	agent := newTestAgent(t,
		gosnmp.SnmpPDU{Name: ".1.3.6.1.2.1.1.1.0", Type: gosnmp.OctetString, Value: []byte("ATEN KVM")},
	)

	client := connectedClient(t, agent, "1")

	result, err := client.Get("1.3.6.1.2.1.1.1.0")
	if err != nil {
		t.Fatalf("GET over v1: %v", err)
	}
	value, ok := result.Value.([]byte)
	if !ok {
		t.Fatalf("sysDescr came back as %T, want an octet string", result.Value)
	}
	if string(value) != "ATEN KVM" {
		t.Errorf("sysDescr = %q, want %q", value, "ATEN KVM")
	}
}

// TestV1BulkWalkFallsBackToWalk checks table walks work on SNMPv1, which has no GETBULK.
func TestV1BulkWalkFallsBackToWalk(t *testing.T) {
	agent := newTestAgent(t,
		gosnmp.SnmpPDU{Name: ".1.3.6.1.2.1.2.2.1.2.1", Type: gosnmp.OctetString, Value: []byte("eth0")},
		gosnmp.SnmpPDU{Name: ".1.3.6.1.2.1.2.2.1.2.2", Type: gosnmp.OctetString, Value: []byte("eth1")},
		gosnmp.SnmpPDU{Name: ".1.3.6.1.2.1.2.2.1.2.3", Type: gosnmp.OctetString, Value: []byte("eth2")},
	)

	client := connectedClient(t, agent, "1")

	results, err := client.BulkWalkAll("1.3.6.1.2.1.2.2.1.2")
	if err != nil {
		t.Fatalf("BulkWalkAll over v1: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("walked %d rows, want 3", len(results))
	}

	// The streaming form has to fall back too; they are separate call sites.
	var streamed int
	if err := client.BulkWalk("1.3.6.1.2.1.2.2.1.2", func(*Result) error {
		streamed++
		return nil
	}); err != nil {
		t.Fatalf("BulkWalk over v1: %v", err)
	}
	if streamed != 3 {
		t.Errorf("streamed %d rows, want 3", streamed)
	}
}

// TestV2cStillUsesGetBulk guards the fallback from becoming the default. The
// bulk path exists because walking a large table one variable at a time is slow,
// and a v2c device must keep using it.
func TestV2cStillUsesGetBulk(t *testing.T) {
	agent := newTestAgent(t,
		gosnmp.SnmpPDU{Name: ".1.3.6.1.2.1.2.2.1.2.1", Type: gosnmp.OctetString, Value: []byte("eth0")},
		gosnmp.SnmpPDU{Name: ".1.3.6.1.2.1.2.2.1.2.2", Type: gosnmp.OctetString, Value: []byte("eth1")},
	)

	client := connectedClient(t, agent, "2c")

	if _, op := client.bulkWalker(); op != "BULKWALK" {
		t.Errorf("a v2c client walks with %q, want BULKWALK", op)
	}
	if _, err := client.BulkWalkAll("1.3.6.1.2.1.2.2.1.2"); err != nil {
		t.Fatalf("BulkWalkAll over v2c: %v", err)
	}
}

// TestV1ChoosesTheWalkOperation pins the choice itself, so a refactor that
// stops consulting the version fails here rather than in production against
// the one device that cannot answer GETBULK.
func TestV1ChoosesTheWalkOperation(t *testing.T) {
	agent := newTestAgent(t,
		gosnmp.SnmpPDU{Name: ".1.3.6.1.2.1.1.1.0", Type: gosnmp.OctetString, Value: []byte("x")},
	)

	client := connectedClient(t, agent, "1")

	if _, op := client.bulkWalker(); op != "WALK" {
		t.Errorf("a v1 client walks with %q, want WALK: there is no GETBULK in v1", op)
	}
}

// connectedClient is newAgentClient for a stated SNMP version.
func connectedClient(t *testing.T, a *testAgent, version string) *Client {
	t.Helper()

	client, err := NewClient(agentDeviceVersion(t, a, version), agentTimeout, 0)
	if err != nil {
		t.Fatalf("NewClient at v%s: %v", version, err)
	}
	if err := client.Connect(); err != nil {
		t.Fatalf("Connect at v%s: %v", version, err)
	}
	t.Cleanup(func() { _ = client.Close() })

	return client
}
