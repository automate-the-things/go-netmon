//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/metrics"
	"github.com/jeremyhahn/go-netmon/internal/mib/loader"
	"github.com/jeremyhahn/go-netmon/internal/mib/storage"
	"github.com/jeremyhahn/go-netmon/internal/poller"
	"github.com/jeremyhahn/go-netmon/internal/testsupport"
	"github.com/jeremyhahn/go-netmon/internal/webui/api"
	"github.com/jeremyhahn/go-netmon/internal/webui/provider"
	webuistorage "github.com/jeremyhahn/go-netmon/internal/webui/storage"
)

const (
	// costDevice keeps this test's series apart from those of the other tests,
	// which poll the same simulator into the same Prometheus.
	costDevice = "endpoint-cost-router"

	// costSysName is the simulator's sysName.
	costSysName = "cisco-router-test"

	// costMetric is a column the simulator answers for both its interfaces.
	costMetric = "snmp_ifInOctets"

	// costAudit is the document that states what each endpoint asks for.
	costAudit = "../../docs/api/engineering.md"
)

// countingProxy forwards to Prometheus and counts what passes through it.
type countingProxy struct {
	*httptest.Server
	requests atomic.Int64
	bytes    atomic.Int64
}

// countedBody adds the bytes read from a response body to a total.
type countedBody struct {
	io.ReadCloser
	total *atomic.Int64
}

func (b countedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.total.Add(int64(n))
	return n, err
}

// newCountingProxy starts a proxy in front of target. Bodies are counted
// uncompressed, as the audit states them.
func newCountingProxy(t *testing.T, target string) *countingProxy {
	t.Helper()

	upstream, err := url.Parse(target)
	if err != nil {
		t.Fatalf("Prometheus URL %q: %v", target, err)
	}

	p := &countingProxy{}
	p.Server = httptest.NewServer(&httputil.ReverseProxy{
		Transport: &http.Transport{DisableCompression: true},
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(upstream)
			r.Out.Header.Del("Accept-Encoding")
			p.requests.Add(1)
		},
		ModifyResponse: func(resp *http.Response) error {
			resp.Body = countedBody{ReadCloser: resp.Body, total: &p.bytes}
			return nil
		},
	})
	t.Cleanup(p.Close)
	return p
}

// awaitSeries waits until query returns a series.
func awaitSeries(t *testing.T, prometheusURL, query string) {
	t.Helper()

	client := &http.Client{Timeout: 10 * time.Second}
	var lastErr error
	for deadline := time.Now().Add(serviceDeadline); time.Now().Before(deadline); time.Sleep(probeInterval) {
		var resp *prometheusResponse
		resp, lastErr = queryPrometheus(t.Context(), client, prometheusURL, query)
		if lastErr == nil && len(resp.Data.Result) > 0 {
			return
		}
	}
	t.Fatalf("no series for %s within %s (last error: %v)", query, serviceDeadline, lastErr)
}

// pollSimulatorOnce polls the simulator as costDevice, and publishes the
// samples and the metric catalog that describes them to Prometheus.
func pollSimulatorOnce(t *testing.T, prometheusURL string, mibLoader *loader.Loader, mibStorage *storage.Storage) {
	t.Helper()

	exporter, err := metrics.NewPrometheusExporter(prometheusURL+"/api/v1/write", 100, time.Second, mibStorage)
	if err != nil {
		t.Fatalf("create exporter: %v", err)
	}
	defer func() {
		if err := exporter.Close(); err != nil {
			t.Errorf("close exporter: %v", err)
		}
	}()

	host, port := snmpTarget()
	p := poller.NewWithExporter(&config.Config{
		Global: config.GlobalConfig{DefaultPollInterval: 5, MaxWorkers: 2, SNMPTimeout: 5, SNMPRetries: 2},
		Devices: []config.Device{{
			Name: costDevice, Address: net.JoinHostPort(host, port), SNMPVersion: "2c",
			Community: probeCommunity, Profile: "default", PollInterval: 5, Enabled: true,
		}},
	}, mibLoader, exporter)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err := p.Start(ctx); err != nil {
		t.Fatalf("start poller: %v", err)
	}
	defer func() {
		if err := p.Stop(); err != nil {
			t.Errorf("stop poller: %v", err)
		}
	}()

	if result := awaitPollResult(t, p, serviceDeadline); result.Error != nil {
		t.Fatalf("poll of the simulator: %v", result.Error)
	}
	awaitSeries(t, prometheusURL, fmt.Sprintf("%s{device=%q}", costMetric, costDevice))
	awaitSeries(t, prometheusURL, fmt.Sprintf("snmp_system_info{device=%q}", costDevice))

	// The catalog describes the metrics already sent, so it follows them.
	catalog := metrics.NewCatalogEmitterFor(exporter)
	catalog.Start(ctx)
	defer catalog.Stop()
	awaitSeries(t, prometheusURL, fmt.Sprintf("snmp_metric_catalog{metric=%q}", costMetric))
}

// serveWebUI serves the management API with prometheusURL as its Prometheus,
// and costDevice with IF-MIB as its stored configuration. It returns the base
// URL and the IDs of the device and the MIB.
func serveWebUI(t *testing.T, prometheusURL string, mibLoader *loader.Loader, mibStorage *storage.Storage) (base string, deviceID, mibID int64) {
	t.Helper()
	ctx := t.Context()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "webui.db")
	store, err := webuistorage.New(dbPath)
	if err != nil {
		t.Fatalf("open the record store: %v", err)
	}
	host, portText := snmpTarget()
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("SNMP port %q: %v", portText, err)
	}
	device := &webuistorage.Device{
		Name: costDevice, Address: host, Port: port, SNMPVersion: "2c", Community: probeCommunity,
	}
	if err := store.CreateDevice(ctx, device); err != nil {
		t.Fatalf("store the device: %v", err)
	}
	module := &webuistorage.MIB{Name: "IF-MIB"}
	if err := store.CreateMIB(ctx, module); err != nil {
		t.Fatalf("store the MIB: %v", err)
	}
	if err := store.AssignMIBToDevice(ctx, device.ID, module.ID); err != nil {
		t.Fatalf("assign the MIB: %v", err)
	}
	// The server opens the store itself, and a store can be open only once.
	if err := store.Close(); err != nil {
		t.Fatalf("close the record store: %v", err)
	}

	promClient := api.NewPrometheusClient(prometheusURL)
	server, err := api.NewServer(api.Config{
		QueryFunc:      promClient.Query,
		MIBProvider:    provider.NewMIBProvider(mibLoader, mibStorage),
		MIBLoader:      mibLoader,
		DBPath:         dbPath,
		MIBStoragePath: dir,
		PromClient:     promClient,
	})
	if err != nil {
		t.Fatalf("create the web UI server: %v", err)
	}
	listener, err := server.Listen(ctx, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(ctx, listener) }()
	t.Cleanup(func() {
		// The test's context has ended, which stops the server.
		<-served
		if err := server.Close(); err != nil {
			t.Errorf("close the web UI server: %v", err)
		}
	})

	// The first dashboard fills the catalog. The audit states what a dashboard
	// costs after that.
	server.RefreshCatalog(ctx)

	return "http://" + listener.Addr().String(), device.ID, module.ID
}

// auditedQueries reads how many Prometheus queries the audit states for route.
func auditedQueries(t *testing.T, route string) int64 {
	t.Helper()

	document, err := os.ReadFile(costAudit)
	if err != nil {
		t.Fatalf("read the endpoint audit: %v", err)
	}
	for line := range strings.Lines(string(document)) {
		rest, found := strings.CutPrefix(line, "| `"+route+"` | ")
		if !found {
			continue
		}
		// The cells after the route are the class, then the queries.
		cells := strings.Split(rest, " | ")
		if len(cells) < 2 {
			break
		}
		queries, err := strconv.ParseInt(cells[1], 10, 64)
		if err != nil {
			t.Fatalf("the audit states %q queries for %s: %v", cells[1], route, err)
		}
		return queries
	}
	t.Fatalf("%s has no row for %s", costAudit, route)
	return 0
}

// TestEndpointCostAgainstPrometheus polls the simulator into a real Prometheus,
// asks each Prometheus-backed endpoint for the device's data through a counting
// proxy, and holds the number of queries against the endpoint audit. The logged
// lines are the figures: queries, bytes from Prometheus, bytes of the reply and
// duration.
func TestEndpointCostAgainstPrometheus(t *testing.T) {
	prometheusURL := prometheusTarget()
	if err := waitForPrometheus(t.Context(), prometheusURL, serviceDeadline); err != nil {
		t.Fatalf("Prometheus not ready: %v", err)
	}
	host, port := snmpTarget()
	if _, err := waitForSNMP(host, port, serviceDeadline); err != nil {
		t.Fatalf("SNMP simulator not ready: %v", err)
	}

	mibLoader, err := loader.New(&config.MIBConfig{
		StoragePath: filepath.Join(t.TempDir(), "mib-storage"),
		Paths:       testsupport.MIBDirs("standard"),
		AutoLoad:    []string{"SNMPv2-MIB", "IF-MIB"},
	})
	if err != nil {
		t.Fatalf("create MIB loader: %v", err)
	}
	t.Cleanup(func() { _ = mibLoader.Close() })
	if err := mibLoader.Load(); err != nil {
		t.Fatalf("load MIBs: %v", err)
	}
	mibStorage, ok := mibLoader.GetStorage().(*storage.Storage)
	if !ok {
		t.Fatal("the MIB loader has no MIB store")
	}

	pollSimulatorOnce(t, prometheusURL, mibLoader, mibStorage)

	proxy := newCountingProxy(t, prometheusURL)
	base, deviceID, mibID := serveWebUI(t, proxy.URL, mibLoader, mibStorage)

	selector := fmt.Sprintf("%s{device=%q}", costMetric, costDevice)
	interfaces := []string{`"ifindex":"1"`, `"ifindex":"2"`}
	client := &http.Client{Timeout: time.Minute}

	for _, call := range []struct {
		route string
		path  string
		body  map[string]string

		// holds is what the reply has to contain of the simulator's data.
		holds []string

		// dashboard is set for a route whose queries depend on the tables in
		// its reply: one for the metric names, then one per table. The audit
		// states the sum for its own fixture.
		dashboard bool
	}{
		{
			route: "POST /api/metrics/query", path: "/api/metrics/query",
			body: map[string]string{"metric": selector, "time_range": "6h"}, holds: interfaces,
		},
		{
			route: "POST /api/metrics/instant", path: "/api/metrics/instant",
			body: map[string]string{"query": selector}, holds: interfaces,
		},
		{
			route: "POST /api/metrics/system-info", path: "/api/metrics/system-info",
			body: map[string]string{"device": costDevice}, holds: []string{costSysName},
		},
		{
			route: "GET /api/devices/{id}/dashboard", path: fmt.Sprintf("/api/devices/%d/dashboard", deviceID),
			holds: []string{costMetric}, dashboard: true,
		},
		{
			route: "GET /api/mibs/{id}/dashboard", path: fmt.Sprintf("/api/mibs/%d/dashboard?device=%s", mibID, costDevice),
			holds: []string{costMetric}, dashboard: true,
		},
	} {
		t.Run(call.route, func(t *testing.T) {
			method, _, _ := strings.Cut(call.route, " ")
			var body []byte
			if call.body != nil {
				var err error
				if body, err = json.Marshal(call.body); err != nil {
					t.Fatalf("encode the request: %v", err)
				}
			}
			req, err := http.NewRequestWithContext(t.Context(), method, base+call.path, bytes.NewReader(body))
			if err != nil {
				t.Fatalf("build the request: %v", err)
			}

			proxy.requests.Store(0)
			proxy.bytes.Store(0)
			start := time.Now()
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			defer resp.Body.Close()
			reply, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("read the reply: %v", err)
			}
			took := time.Since(start)

			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status %d, want 200: %.200s", resp.StatusCode, reply)
			}
			for _, want := range call.holds {
				if !bytes.Contains(reply, []byte(want)) {
					t.Errorf("the reply does not hold %s: %.500s", want, reply)
				}
			}

			want := auditedQueries(t, call.route)
			if call.dashboard {
				var dashboard api.Dashboard
				if err := json.Unmarshal(reply, &dashboard); err != nil {
					t.Fatalf("decode the dashboard: %v", err)
				}
				if len(dashboard.Tables) == 0 {
					t.Error("the dashboard has no table, and the simulator answers ifTable")
				}
				want = 1 + int64(len(dashboard.Tables))
			}
			if got := proxy.requests.Load(); got != want {
				t.Errorf("%d Prometheus queries, want %d", got, want)
			}
			t.Logf("%s: %d queries, %d B from Prometheus, reply %d B, %s",
				call.route, proxy.requests.Load(), proxy.bytes.Load(), len(reply), took.Round(time.Microsecond))
		})
	}
}
