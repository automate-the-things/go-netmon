package api

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/gosnmp/gosnmp"

	"github.com/jeremyhahn/go-netmon/internal/mib"
	mibstorage "github.com/jeremyhahn/go-netmon/internal/mib/storage"
	"github.com/jeremyhahn/go-netmon/internal/testsupport"
)

// Walks of a real agent on loopback, through the routes a client calls.

// walkRoot is the subtree the agents below fill.
const walkRoot = "1.3.6.1.2.1.2.2.1.10"

// walkAgent starts an agent serving count counters under walkRoot.
func walkAgent(t *testing.T, count int) *testsupport.SNMPAgent {
	t.Helper()

	objects := make([]gosnmp.SnmpPDU, 0, count)
	for i := 1; i <= count; i++ {
		objects = append(objects, testsupport.Counter32(walkRoot+"."+strconv.Itoa(i), uint(i)))
	}
	agent, err := testsupport.NewPollableAgent(objects...)
	if err != nil {
		t.Fatalf("start agent: %v", err)
	}
	t.Cleanup(func() { _ = agent.Close() })
	return agent
}

// slowRelay forwards datagrams to an agent after delay, which makes a device
// that answers every request, late. It returns the address to walk.
func slowRelay(t *testing.T, agent string, delay time.Duration) string {
	t.Helper()

	front, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("bind relay: %v", err)
	}
	t.Cleanup(func() { _ = front.Close() })

	forward := func(request []byte, client net.Addr) {
		time.Sleep(delay)

		back, err := net.Dial("udp", agent)
		if err != nil {
			return
		}
		defer func() { _ = back.Close() }()
		_ = back.SetDeadline(time.Now().Add(time.Second))

		if _, err = back.Write(request); err != nil {
			return
		}
		answer := make([]byte, 65535)
		n, err := back.Read(answer)
		if err != nil {
			return
		}
		_, _ = front.WriteTo(answer[:n], client)
	}

	go func() {
		buf := make([]byte, 65535)
		for {
			n, client, err := front.ReadFrom(buf)
			if err != nil {
				return
			}
			go forward(append([]byte(nil), buf[:n]...), client)
		}
	}()

	return front.LocalAddr().String()
}

// directWalkBody is the POST /api/snmp/walk body for a device at address.
func directWalkBody(t *testing.T, address, oid string, limit int) string {
	t.Helper()

	access := testsupport.PollableAccess()
	body, err := json.Marshal(map[string]any{
		"address":       address,
		"snmp_version":  access.SNMPVersion,
		"community":     access.Community,
		"username":      access.Username,
		"auth_protocol": access.AuthProtocol,
		"auth_password": access.AuthPassword,
		"oid":           oid,
		"limit":         limit,
	})
	if err != nil {
		t.Fatalf("encode body: %v", err)
	}
	return string(body)
}

// TestASlowWalkOutlivesTheServerWriteTimeout walks a device that answers every
// request but needs longer than ServerWriteTimeout for the whole subtree. The
// server carries its production timeouts, so the walk handlers must extend them.
func TestASlowWalkOutlivesTheServerWriteTimeout(t *testing.T) {
	t.Parallel()

	const (
		objects = 700 // 14 GETBULK answers of 50, and one that ends the walk
		delay   = 1200 * time.Millisecond
	)
	address := slowRelay(t, walkAgent(t, objects).Addr(), delay)

	s := newTestServer(t)
	id := storeDevice(t, s, "core-01", address)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := newHTTPServer(listener.Addr().String(), s.router)
	go func() { _ = srv.Serve(listener) }()
	t.Cleanup(func() { _ = srv.Close() })
	base := "http://" + listener.Addr().String()

	requests := map[string]struct{ method, path, body string }{
		"stored device": {
			http.MethodGet,
			"/api/devices/" + itoa(id) + "/walk?limit=1000&oid=" + walkRoot, "",
		},
		"address": {
			http.MethodPost, "/api/snmp/walk", directWalkBody(t, address, walkRoot, 1000),
		},
	}

	for name, tt := range requests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			req, err := http.NewRequestWithContext(t.Context(), tt.method, base+tt.path, strings.NewReader(tt.body))
			if err != nil {
				t.Fatalf("build request: %v", err)
			}

			start := time.Now()
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("the server closed the connection after %v without an answer: %v", time.Since(start), err)
			}
			defer func() { _ = resp.Body.Close() }()

			var walk SNMPWalkResponse
			if err := json.NewDecoder(resp.Body).Decode(&walk); err != nil {
				t.Fatalf("body is not a walk result: %v", err)
			}
			if elapsed := time.Since(start); elapsed <= ServerWriteTimeout {
				t.Fatalf("the walk took %v, too short to test ServerWriteTimeout (%v)", elapsed, ServerWriteTimeout)
			}
			if resp.StatusCode != http.StatusOK || walk.Count != objects {
				t.Errorf("status %d with %d objects (error %q), want 200 with %d",
					resp.StatusCode, walk.Count, walk.Error, objects)
			}
		})
	}
}

// serveWalk sends one request through the routes and decodes a walk result.
func serveWalk(t *testing.T, s *Server, method, path, body string) (int, SNMPWalkResponse) {
	t.Helper()

	rec := httptest.NewRecorder()
	s.router.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))

	var walk SNMPWalkResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &walk); err != nil {
		t.Fatalf("status %d, body %q is not a walk result: %v", rec.Code, rec.Body.String(), err)
	}
	return rec.Code, walk
}

// TestWalkStopsAtItsLimit walks past the limit: the walk must stop asking the
// device, and the answer must say that it is not the whole subtree.
func TestWalkStopsAtItsLimit(t *testing.T) {
	t.Parallel()

	const limit = 60
	agent := walkAgent(t, 1000)
	s := newTestServer(t)
	id := storeDevice(t, s, "core-01", agent.Addr())

	requests := map[string]struct{ method, path, body string }{
		"stored device": {
			http.MethodGet,
			"/api/devices/" + itoa(id) + "/walk?limit=" + strconv.Itoa(limit) + "&oid=" + walkRoot, "",
		},
		"address": {
			http.MethodPost, "/api/snmp/walk", directWalkBody(t, agent.Addr(), walkRoot, limit),
		},
	}

	for name, tt := range requests {
		t.Run(name, func(t *testing.T) {
			before := agent.Requests()
			status, walk := serveWalk(t, s, tt.method, tt.path, tt.body)

			if status != http.StatusOK || !walk.Success {
				t.Fatalf("status %d (error %q), want a successful walk", status, walk.Error)
			}
			if !walk.Truncated {
				t.Error("a walk stopped by its limit was not reported as truncated")
			}
			if walk.Count != limit || len(walk.Varbinds) != limit {
				t.Errorf("count %d with %d objects, want %d", walk.Count, len(walk.Varbinds), limit)
			}
			if !strings.Contains(walk.Message, "limit") {
				t.Errorf("message %q does not mention the limit", walk.Message)
			}
			// The whole subtree needs 20 requests of 50 objects.
			if asked := agent.Requests() - before; asked > 10 {
				t.Errorf("the agent was asked %d times, so the walk went on past its limit", asked)
			}
		})
	}

	t.Run("a limit the subtree fits in", func(t *testing.T) {
		small := walkAgent(t, limit)
		status, walk := serveWalk(t, s, http.MethodPost, "/api/snmp/walk",
			directWalkBody(t, small.Addr(), walkRoot, limit))
		if status != http.StatusOK || walk.Count != limit || walk.Truncated {
			t.Errorf("status %d, count %d, truncated %v; want 200 with all %d objects and no truncation",
				status, walk.Count, walk.Truncated, limit)
		}
	})
}

// TestWalkRefusals covers the requests the walk routes refuse.
func TestWalkRefusals(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, method, path, body string
		status                   int
		mentions                 string
	}{
		{"an unknown device", http.MethodGet, "/api/devices/4242/walk", "",
			http.StatusNotFound, "device not found"},
		{"no address", http.MethodPost, "/api/snmp/walk", `{"snmp_version":"` + pollableVersionV + `"}`,
			http.StatusBadRequest, "address"},
		{"no snmp_version", http.MethodPost, "/api/snmp/walk", `{"address":"127.0.0.1"}`,
			http.StatusBadRequest, "version"},
	}

	s := newTestServer(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			s.router.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body)))

			if rec.Code != tt.status {
				t.Errorf("status = %d, want %d (body %q)", rec.Code, tt.status, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tt.mentions) {
				t.Errorf("body %q does not mention %q", rec.Body.String(), tt.mentions)
			}
		})
	}
}

// TestWalkNamesObjectsFromTheMIBStore checks the lookup: an instance gets the
// name of the object it belongs to, and a registration node names nothing.
func TestWalkNamesObjectsFromTheMIBStore(t *testing.T) {
	t.Parallel()

	store, err := mibstorage.New(t.TempDir())
	if err != nil {
		t.Fatalf("create MIB storage: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	for _, object := range []*mib.OIDMetadata{
		{OID: "1.3.6.1.2.1", Name: "mib-2", Module: "SNMPv2-SMI", Access: "unknown"},
		{OID: "1.3.6.1.2.1.1.1", Name: "sysDescr", Module: "SNMPv2-MIB", Type: "DisplayString", IsScalar: true},
		{OID: "1.3.6.1.2.1.2.2.1.10", Name: "ifInOctets", Module: "IF-MIB", Type: "Counter32", IsColumn: true},
		{OID: "1.3.6.1.4.1", Name: "enterprises", Module: "SNMPv2-SMI", Access: "unknown"},
	} {
		if storeErr := store.StoreOID(object); storeErr != nil {
			t.Fatalf("store %s: %v", object.Name, storeErr)
		}
	}

	agent, err := testsupport.NewPollableAgent(
		testsupport.OctetString("1.3.6.1.2.1.1.1.0", "a router"),
		testsupport.Counter32("1.3.6.1.2.1.2.2.1.10.7", 42),
		testsupport.Integer("1.3.6.1.4.1.99999.1.0", 1),
	)
	if err != nil {
		t.Fatalf("start agent: %v", err)
	}
	t.Cleanup(func() { _ = agent.Close() })

	s := newTestServer(t)
	s.mibLoader = &mockMIBLoaderForDashboard{storage: store}
	s.router = mux.NewRouter()
	s.routes()

	status, walk := serveWalk(t, s, http.MethodPost, "/api/snmp/walk",
		directWalkBody(t, agent.Addr(), WalkDefaultRoot, 0))
	if status != http.StatusOK {
		t.Fatalf("status %d (error %q), want 200", status, walk.Error)
	}

	want := []SNMPWalkVarbind{
		{OID: "1.3.6.1.2.1.1.1.0", Name: "sysDescr", Module: "SNMPv2-MIB", Type: "OctetString", Value: "a router"},
		{OID: "1.3.6.1.2.1.2.2.1.10.7", Name: "ifInOctets", Module: "IF-MIB", Type: "Counter32", Value: "42"},
		{OID: "1.3.6.1.4.1.99999.1.0", Type: "Integer", Value: "1"},
	}
	if len(walk.Varbinds) != len(want) {
		t.Fatalf("walked %+v, want %+v", walk.Varbinds, want)
	}
	for i := range want {
		if walk.Varbinds[i] != want[i] {
			t.Errorf("object %d = %+v, want %+v", i, walk.Varbinds[i], want[i])
		}
	}
}
