package snmp

import (
	"strings"
	"testing"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/credential"
)

// poolDevice names a device in the pool and points it at addr.
func poolDevice(name, addr string) *config.Device {
	return pollableDevice(name, addr)
}

// pooledClient asks pool for a client of device the way the poller does: with
// the credentials sealed out of the device. The caller's device is unchanged.
func pooledClient(t *testing.T, pool *Pool, device *config.Device) (*Client, error) {
	t.Helper()

	sealed := *device
	creds, err := SealCredentials(t.Context(), credential.Default(), &sealed)
	if err != nil {
		t.Fatalf("SealCredentials: %v", err)
	}
	t.Cleanup(func() { _ = creds.Destroy() })
	return pool.GetOrCreateWithCredentials(&sealed, creds)
}

func TestPoolGetOrCreateReportsConnectFailure(t *testing.T) {
	pool := NewPool(agentTimeout, 0)

	_, err := pooledClient(t, pool, poolDevice("unroutable", unroutableAddress))
	if err == nil {
		t.Fatal("GetOrCreate reported success for a device it could not connect to")
	}
	if !strings.Contains(err.Error(), unroutableAddress) {
		t.Errorf("error %q does not name the address that failed", err)
	}
	if pool.Size() != 0 {
		t.Errorf("pool holds %d clients; a device that never connected must not be cached", pool.Size())
	}
}

// TestPoolRemoveReportsCloseFailure covers the path where the socket is already
// gone — a device whose connection was torn down underneath the pool. Remove
// must surface that rather than swallow it, because the caller is usually
// deleting the device and needs to know the teardown was not clean.
func TestPoolRemoveReportsCloseFailure(t *testing.T) {
	pool := NewPool(agentTimeout, 0)

	client, err := pooledClient(t, pool, poolDevice("router", newTestAgent(t, systemGroup()...).addr()))
	if err != nil {
		t.Fatalf("GetOrCreate: %v", err)
	}
	// Close the socket behind the pool's back, so the pool's own Close fails.
	if closeErr := client.Close(); closeErr != nil {
		t.Fatalf("Close: %v", closeErr)
	}

	err = pool.Remove("router")
	if err == nil {
		t.Fatal("Remove reported success for a client whose socket could not be closed")
	}
	if !strings.Contains(err.Error(), "close") {
		t.Errorf("error %q does not say the close failed", err)
	}

	// Reporting the failure is only half of it. A failed close used to leave
	// the client in the pool, and because Close leaves conn.Conn set,
	// IsConnected still reports true — so GetOrCreate would hand the same
	// dead socket back for the life of the process.
	if pool.Size() != 0 {
		t.Error("Remove kept a client whose socket it had already closed")
	}

	replacement, err := pooledClient(t, pool, poolDevice("router", newTestAgent(t, systemGroup()...).addr()))
	if err != nil {
		t.Fatalf("GetOrCreate after a failed Remove: %v", err)
	}
	if replacement == client {
		t.Error("GetOrCreate handed back the dead client instead of dialing a new one")
	}
}

func TestPoolCloseAllReportsCloseFailure(t *testing.T) {
	pool := NewPool(agentTimeout, 0)

	client, err := pooledClient(t, pool, poolDevice("router", newTestAgent(t, systemGroup()...).addr()))
	if err != nil {
		t.Fatalf("GetOrCreate: %v", err)
	}
	if closeErr := client.Close(); closeErr != nil {
		t.Fatalf("Close: %v", closeErr)
	}

	err = pool.CloseAll()
	if err == nil {
		t.Fatal("CloseAll reported success although one client failed to close")
	}
	if !strings.Contains(err.Error(), "router") {
		t.Errorf("error %q does not name the client that failed", err)
	}
	// The pool is emptied regardless: a failed close must not leave a client
	// behind for the next caller to be handed.
	if pool.Size() != 0 {
		t.Errorf("pool holds %d clients after CloseAll, want 0", pool.Size())
	}
}

func TestPoolHealthCheck(t *testing.T) {
	pool := NewPool(agentTimeout, 0)

	healthy := newTestAgent(t, systemGroup()...)
	unresponsive := newTestAgent(t, systemGroup()...)
	unresponsive.silent.Store(true)

	if _, err := pooledClient(t, pool, poolDevice("healthy", healthy.addr())); err != nil {
		t.Fatalf("GetOrCreate(healthy): %v", err)
	}
	if _, err := pooledClient(t, pool, poolDevice("unresponsive", unresponsive.addr())); err != nil {
		t.Fatalf("GetOrCreate(unresponsive): %v", err)
	}

	results := pool.HealthCheck()
	if len(results) != 2 {
		t.Fatalf("HealthCheck reported on %d devices, want 2", len(results))
	}
	if err, ok := results["healthy"]; !ok || err != nil {
		t.Errorf("healthy device reported %v, want nil", err)
	}
	if err, ok := results["unresponsive"]; !ok || err == nil {
		t.Error("a device that never answers was reported healthy")
	}
}

// TestPoolReplacesADisconnectedClient: a pooled client without a socket is not
// handed out; the pool dials a new one in its place.
func TestPoolReplacesADisconnectedClient(t *testing.T) {
	pool := NewPool(agentTimeout, 0)
	device := poolDevice("router", newTestAgent(t, systemGroup()...).addr())

	disconnected, err := NewClient(device, agentTimeout, 0)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	pool.clients[device.Name] = disconnected

	client, err := pooledClient(t, pool, device)
	if err != nil {
		t.Fatalf("GetOrCreateWithCredentials: %v", err)
	}
	if client == disconnected {
		t.Error("the pool handed out a client that has no socket")
	}
	if !client.IsConnected() {
		t.Error("the replacement client is not connected")
	}
	if pool.Size() != 1 {
		t.Errorf("pool holds %d clients, want the replacement only", pool.Size())
	}
}
