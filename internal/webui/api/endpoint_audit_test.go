package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gorilla/mux"
	"github.com/gosnmp/gosnmp"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/mib/loader"
	"github.com/jeremyhahn/go-netmon/internal/promname"
	"github.com/jeremyhahn/go-netmon/internal/testsupport"
	"github.com/jeremyhahn/go-netmon/internal/webui/alarm"
	"github.com/jeremyhahn/go-netmon/internal/webui/client"
	webuistorage "github.com/jeremyhahn/go-netmon/internal/webui/storage"
)

// auditDocument holds the endpoint audit. Its route table is what the tests in
// this file check the server against, so the two cannot drift apart.
const auditDocument = "../../../docs/api/engineering.md"

// auditHeading opens the section of the web UI's routes. The poller's have a
// section of their own, which no test walks.
const auditHeading = "\n## Management API routes\n"

// auditRow is one row of the audit's route table: a route, or one form of a
// route whose cost depends on what the request asks for.
type auditRow struct {
	name       string // the first cell without its backquotes; unique
	route      string // "METHOD /path", without a query string or a form
	class      string
	prometheus string
	poller     string
	snmp       string
}

// auditCall is the request that exercises one row of the audit.
type auditCall struct {
	row  string
	path string // the path with the fixture's IDs in it, and any query string
	body string

	// answer is text of the fixture's data that the reply must hold. Every
	// live route has one: a request counted is not yet an answer returned.
	answer string

	// background marks a route that goes on working after it has replied.
	background bool
}

const (
	routeWebSocket      = "GET /ws"
	auditEstimate       = `{"object_oids":[],"scalar_interval":60,"table_interval":60}`
	auditDeviceBody     = `{"name":"core-01","address":"192.0.2.1","port":161,{access},"poll_interval":60,"enabled":true}`
	auditDirectSNMPBody = `{"address":"{agent-host}","port":{agent-port},{access}}`
)

// auditCalls names one request for every row of the audit except the
// WebSocket, whose cost is per streaming round and not per request.
var auditCalls = []auditCall{
	{row: "GET /api/poller/config", path: "/api/poller/config"},
	{row: "GET /api/config/export", path: "/api/config/export"},
	{row: "POST /api/config/import", path: "/api/config/import", body: "{bundle}"},
	{row: "POST /api/config/import?apply=true", path: "/api/config/import?apply=true", body: "{bundle}", background: true},

	{row: "GET /api/devices", path: "/api/devices"},
	{row: "POST /api/devices", path: "/api/devices", body: strings.Replace(auditDeviceBody, "core-01", "core-02", 1)},
	{row: "GET /api/devices/{id}", path: "/api/devices/1"},
	{row: "PUT /api/devices/{id}", path: "/api/devices/1", body: auditDeviceBody},
	{row: "DELETE /api/devices/{id}", path: "/api/devices/1"},

	{row: "GET /api/devices/{id}/status", path: "/api/devices/1/status", answer: `"metrics_collected":1000`},
	{row: "GET /api/devices/status", path: "/api/devices/status", answer: `"metrics_collected":1000`},
	{row: "GET /api/devices/status/{name}", path: "/api/devices/status/core-01", answer: `"metrics_collected":1000`},

	{row: "POST /api/devices/{id}/test-snmp", path: "/api/devices/1/test-snmp", answer: auditSysDescr},
	{row: "POST /api/snmp/test", path: "/api/snmp/test", body: auditDirectSNMPBody, answer: auditSysDescr},
	{row: "GET /api/devices/{id}/walk", path: "/api/devices/1/walk", answer: auditSysDescr},
	{row: "POST /api/snmp/walk", path: "/api/snmp/walk", body: auditDirectSNMPBody, answer: auditSysDescr},

	{row: "GET /api/devices/{id}/mibs", path: "/api/devices/1/mibs"},
	{row: "POST /api/devices/{id}/mibs", path: "/api/devices/1/mibs", body: `{"mib_id":1}`, answer: `"series":1000`},
	{row: "DELETE /api/devices/{id}/mibs/{mibId}", path: "/api/devices/1/mibs/1"},
	{row: "GET /api/devices/{id}/mibs/{mibId}/assignment", path: "/api/devices/1/mibs/1/assignment"},
	{row: "PUT /api/devices/{id}/mibs/{mibId}/assignment", path: "/api/devices/1/mibs/1/assignment", body: auditEstimate},
	{row: "GET /api/devices/{id}/mibs/{mibId}/estimate", path: "/api/devices/1/mibs/1/estimate", answer: "1000"},
	{row: "GET /api/devices/{id}/mibs/{mibId}/objects", path: "/api/devices/1/mibs/1/objects", answer: "testFanHours"},

	{row: "GET /api/devices/{id}/profiles", path: "/api/devices/1/profiles"},
	{row: "POST /api/devices/{deviceId}/profiles/{profileId}", path: "/api/devices/1/profiles/2"},
	{row: "DELETE /api/devices/{deviceId}/profiles/{profileId}", path: "/api/devices/1/profiles/1"},

	{row: "GET /api/profiles", path: "/api/profiles"},
	{row: "POST /api/profiles", path: "/api/profiles", body: `{"name":"spine"}`},
	{row: "GET /api/profiles/{id}", path: "/api/profiles/1"},
	{row: "PUT /api/profiles/{id}", path: "/api/profiles/1", body: `{"name":"access"}`},
	{row: "DELETE /api/profiles/{id}", path: "/api/profiles/2"},
	{row: "GET /api/profiles/{id}/mibs", path: "/api/profiles/1/mibs"},
	{row: "POST /api/profiles/{id}/mibs", path: "/api/profiles/1/mibs", body: `{"mib_id":2}`},
	{row: "DELETE /api/profiles/{id}/mibs/{mibId}", path: "/api/profiles/1/mibs/1"},
	{row: "GET /api/profiles/{id}/mibs/{mibId}/assignment", path: "/api/profiles/1/mibs/1/assignment"},
	{row: "PUT /api/profiles/{id}/mibs/{mibId}/assignment", path: "/api/profiles/1/mibs/1/assignment", body: auditEstimate},
	{row: "GET /api/profiles/{id}/devices", path: "/api/profiles/1/devices"},

	{row: "GET /api/alarms", path: "/api/alarms"},

	{row: "POST /api/mibs/import", path: "/api/mibs/import", body: "{module}", background: true},
	{row: "GET /api/mibs", path: "/api/mibs"},
	{row: "GET /api/mibs?filter=available", path: "/api/mibs?filter=available", answer: auditModule},
	{row: "GET /api/mibs?filter=available&device=", path: "/api/mibs?filter=available&device=core-01", answer: auditModule},
	{row: "GET /api/mibs/{id}", path: "/api/mibs/1"},
	{row: "DELETE /api/mibs/{id}", path: "/api/mibs/2"},
	{row: "PUT /api/mibs/{id}/tags", path: "/api/mibs/1/tags", body: `{"tags":["core"]}`},
	{row: "GET /api/mibs/{id}/tables", path: "/api/mibs/1/tables"},
	{row: "GET /api/mibs/{id}/dashboard", path: "/api/mibs/1/dashboard?device=core-01", answer: "snmp_testFanHours"},
	{row: "GET /api/mibs/{name}", path: "/api/mibs/IF-MIB"},

	{row: "POST /api/dashboards/generate", path: "/api/dashboards/generate", body: `{"device_id":1,"mib_ids":[1]}`, answer: "snmp_testFanHours"},
	{row: "GET /api/devices/{id}/dashboard", path: "/api/devices/1/dashboard", answer: "snmp_testFanHours"},

	{row: "POST /api/metrics/query", path: "/api/metrics/query", body: `{"metric":"snmp_testPortSpeed","time_range":"6h"}`, answer: `"testportindex":"125"`},
	{row: "POST /api/metrics/instant", path: "/api/metrics/instant", body: `{"query":"snmp_testPortSpeed"}`, answer: `"testportindex":"125"`},
	{row: "POST /api/metrics/instant (label_values)", path: "/api/metrics/instant", body: `{"query":"label_values({device=\"core-01\"}, testportindex)"}`, answer: `"testportindex":"125"`},
	{row: "POST /api/metrics/system-info", path: "/api/metrics/system-info", body: `{"device":"core-01"}`, answer: auditSysDescr},

	{row: "GET /api/learned-tables", path: "/api/learned-tables", answer: "testFanTable"},
	{row: "GET /", path: "/"},
}

// The fixture's module: two tables of four columns, 125 rows each, which is
// the 1,000 series the audit's figures are measured with.
const (
	auditModule       = "TEST-AUDIT-MIB"
	auditRoot         = "1.3.6.1.4.1.99997"
	auditDevice       = "core-01"
	auditSysDescr     = "endpoint audit agent"
	auditRowsPerTable = 125
	auditCatalogReads = 4

	auditSettleDeadline = 5 * time.Second
	auditSettleTime     = 200 * time.Millisecond

	// auditCells is how many cells a row of the audit has.
	auditCells = 8
)

// auditTables names each table's index and value columns.
var auditTables = [][]string{
	{"testPortIndex", "testPortSpeed", "testPortQueue", "testPortDrops", "testPortFaults"},
	{"testFanIndex", "testFanRpm", "testFanTarget", "testFanAlerts", "testFanHours"},
}

// auditMIB is the source of the fixture's module, so the server reads it with
// the parser and the object store a deployment uses.
func auditMIB() string {
	var b strings.Builder
	b.WriteString(auditModule + ` DEFINITIONS ::= BEGIN

IMPORTS
    MODULE-IDENTITY, OBJECT-TYPE, Integer32, enterprises
        FROM SNMPv2-SMI;

testAuditMIB MODULE-IDENTITY
    LAST-UPDATED "202401010000Z"
    ORGANIZATION "go-netmon tests"
    CONTACT-INFO  "go-netmon"
    DESCRIPTION   "Two tables, for measuring what an endpoint costs."
    REVISION      "202401010000Z"
    DESCRIPTION   "Initial revision."
    ::= { enterprises 99997 }
`)
	for i, columns := range auditTables {
		table := strings.TrimSuffix(columns[0], "Index")
		entryType := strings.ToUpper(table[:1]) + table[1:] + "Entry"
		fmt.Fprintf(&b, `
%[1]sTable OBJECT-TYPE
    SYNTAX      SEQUENCE OF %[2]s
    MAX-ACCESS  not-accessible
    STATUS      current
    DESCRIPTION "A table."
    ::= { testAuditMIB %[3]d }

%[1]sEntry OBJECT-TYPE
    SYNTAX      %[2]s
    MAX-ACCESS  not-accessible
    STATUS      current
    DESCRIPTION "A row."
    INDEX       { %[4]s }
    ::= { %[1]sTable 1 }

%[2]s ::= SEQUENCE {
`, table, entryType, i+1, columns[0])
		for n, column := range columns {
			comma := ","
			if n == len(columns)-1 {
				comma = ""
			}
			fmt.Fprintf(&b, "    %s Integer32%s\n", column, comma)
		}
		b.WriteString("}\n")
		for n, column := range columns {
			access := "read-only"
			if n == 0 {
				access = "not-accessible"
			}
			fmt.Fprintf(&b, `
%s OBJECT-TYPE
    SYNTAX      Integer32
    MAX-ACCESS  %s
    STATUS      current
    DESCRIPTION "A column."
    ::= { %sEntry %d }
`, column, access, table, n+1)
		}
	}
	b.WriteString("\nEND\n")
	return b.String()
}

// auditSeries is one series as Prometheus holds it.
type auditSeries struct {
	name   string
	labels map[string]string
	value  int
}

// auditSeriesSet lists the 1,000 series the poller exports for the fixture's
// device.
func auditSeriesSet() []auditSeries {
	var set []auditSeries
	for t, columns := range auditTables {
		for c, column := range columns[1:] {
			for row := 1; row <= auditRowsPerTable; row++ {
				name := promname.MetricName(column)
				set = append(set, auditSeries{
					name: name,
					labels: map[string]string{
						promname.NameLabel:              name,
						"device":                        auditDevice,
						"module":                        auditModule,
						promname.OIDLabel:               fmt.Sprintf("%s.%d.1.%d.%d", auditRoot, t+1, c+2, row),
						promname.IndexLabel(columns[0]): strconv.Itoa(row),
					},
					value: row,
				})
			}
		}
	}
	return set
}

// upstream is a stand-in for a service the web UI reads. It counts the
// requests it receives and the bytes of the bodies it answers with.
type upstream struct {
	*httptest.Server
	requests atomic.Int64
	bytes    atomic.Int64
}

func newUpstream(t *testing.T, answer func(*http.Request) any) *upstream {
	t.Helper()

	u := &upstream{}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := json.Marshal(answer(r))
		if err != nil {
			t.Errorf("encode the stand-in's answer to %s: %v", r.URL.Path, err)
		}
		u.requests.Add(1)
		u.bytes.Add(int64(len(body)))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	t.Cleanup(u.Close)
	return u
}

func (u *upstream) reset() {
	u.requests.Store(0)
	u.bytes.Store(0)
}

// settle waits for the work a handler left running after its reply: until the
// wanted count is there, and then long enough to see a request too many.
func (u *upstream) settle(want int64) {
	deadline := time.Now().Add(auditSettleDeadline)
	for u.requests.Load() < want && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(auditSettleTime)
}

// auditPrometheus answers the queries the web UI makes with the fixture's
// series. It dispatches on the query's text, as the catalog's stand-in does.
func auditPrometheus(t *testing.T) *upstream {
	t.Helper()

	set := auditSeriesSet()
	now := float64(time.Now().Unix())

	success := func(data any) any { return map[string]any{"status": "success", "data": data} }
	vector := func(rows []map[string]string, value func(int) int) any {
		result := make([]any, 0, len(rows))
		for i, labels := range rows {
			result = append(result, map[string]any{
				"metric": labels, "value": []any{now, strconv.Itoa(value(i))},
			})
		}
		return success(map[string]any{"resultType": "vector", "result": result})
	}
	one := func(int) int { return 1 }
	named := func(query string) []auditSeries {
		var found []auditSeries
		for _, series := range set {
			if strings.Contains(query, series.name) {
				found = append(found, series)
			}
		}
		return found
	}

	var names, catalog []map[string]string
	for t, columns := range auditTables {
		for c, column := range columns[1:] {
			name := promname.MetricName(column)
			names = append(names, map[string]string{promname.NameLabel: name})
			catalog = append(catalog, map[string]string{
				catMetric: name, catModule: auditModule, catObject: column,
				catOID:  fmt.Sprintf("%s.%d.1.%d", auditRoot, t+1, c+2),
				catKind: "gauge", catDescription: "A column.",
				catIndexLabels: promname.IndexLabel(columns[0]),
			})
		}
	}

	return newUpstream(t, func(r *http.Request) any {
		query := r.FormValue("query")
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/v1/label/"):
			label := strings.Split(r.URL.Path, "/")[4]
			var values []string
			for _, series := range set {
				if value := series.labels[label]; value != "" && !slices.Contains(values, value) {
					values = append(values, value)
				}
			}
			return success(values)
		case r.URL.Path == "/api/v1/query_range":
			return success(map[string]any{"resultType": "matrix", "result": rangeOf(t, r.Form, named(query))})
		case strings.Contains(query, catalogEnumMetric):
			return vector(nil, one)
		case strings.Contains(query, catalogMetric):
			return vector(catalog, one)
		case strings.Contains(query, "count by ("+promname.NameLabel+")"):
			return vector(names, func(int) int { return auditRowsPerTable })
		case strings.HasPrefix(query, "count by ("):
			label, _, _ := strings.Cut(strings.TrimPrefix(query, "count by ("), ")")
			var rows []map[string]string
			for row := 1; row <= auditRowsPerTable; row++ {
				rows = append(rows, map[string]string{label: strconv.Itoa(row)})
			}
			return vector(rows, one)
		case strings.HasPrefix(query, "snmp_system_info"):
			return vector([]map[string]string{{
				promname.NameLabel: "snmp_system_info", "device": auditDevice, "sys_descr": auditSysDescr,
			}}, one)
		default:
			found := named(query)
			rows := make([]map[string]string, len(found))
			for i, series := range found {
				rows[i] = series.labels
			}
			return vector(rows, func(i int) int { return found[i].value })
		}
	})
}

// rangeOf answers a range query with a point at every step, as Prometheus
// does for a series polled without a gap.
func rangeOf(t *testing.T, form url.Values, set []auditSeries) []any {
	number := func(name string) float64 {
		value, err := strconv.ParseFloat(strings.TrimSuffix(form.Get(name), "s"), 64)
		if err != nil {
			t.Errorf("range query %s = %q: %v", name, form.Get(name), err)
		}
		return value
	}
	start, end, step := number("start"), number("end"), number("step")
	if step <= 0 {
		return nil
	}

	result := make([]any, 0, len(set))
	for _, series := range set {
		var points []any
		for at := start; at <= end; at += step {
			points = append(points, []any{at, strconv.Itoa(series.value)})
		}
		result = append(result, map[string]any{"metric": series.labels, "values": points})
	}
	return result
}

// auditPoller answers the poller's control API for one polled device.
func auditPoller(t *testing.T) *upstream {
	t.Helper()

	status := client.DeviceStatus{
		Name: auditDevice, Connected: true, LastPollSuccess: true,
		LastPollTime: time.Now(), MetricsCollected: len(auditSeriesSet()), PollInterval: "1m0s",
	}
	tables := map[string]any{}
	for i, columns := range auditTables {
		entry := fmt.Sprintf("%s.%d.1", auditRoot, i+1)
		var oids []string
		for c := range columns[1:] {
			oids = append(oids, fmt.Sprintf("%s.%d", entry, c+2))
		}
		tables[entry] = map[string]any{
			"entry_oid": entry, "table_name": strings.TrimSuffix(columns[0], "Index") + "Table",
			"index_names": columns[:1], "column_oids": oids,
			"sample_count": auditRowsPerTable * len(oids), "source": "mib",
		}
	}

	return newUpstream(t, func(r *http.Request) any {
		switch {
		case r.URL.Path == "/api/oid-learner/tables":
			return map[string]any{"tables": tables}
		case strings.HasSuffix(r.URL.Path, "/status"):
			return status
		case r.Method == http.MethodGet:
			return client.ListDevicesResponse{
				Devices: []client.DeviceInfo{{Name: auditDevice, Enabled: true, Status: &status}}, Count: 1,
			}
		default:
			return map[string]any{"status": "ok"}
		}
	})
}

// auditServer is a server wired as cmd/webui/main.go wires the running one,
// with a counting stand-in for each thing it can ask: Prometheus, the poller
// and the SNMP agent of a device.
//
// Device 1 has profile 1 and MIB 1, the two-table module; profile 1 has MIB 1.
// MIB 2 and profile 2 are assigned to nothing.
type auditServer struct {
	server     *Server
	prometheus *upstream
	poller     *upstream
	agent      *testsupport.SNMPAgent
	agentHost  string
	agentPort  int

	// catalogFill is how many queries filling the metric catalog took.
	catalogFill int64
}

func newAuditServer(t *testing.T) *auditServer {
	t.Helper()
	ctx := t.Context()

	seriesSet := auditSeriesSet()
	objects := make([]gosnmp.SnmpPDU, 0, 3+len(seriesSet))
	objects = append(objects,
		testsupport.OctetString("1.3.6.1.2.1.1.1.0", auditSysDescr),
		testsupport.TimeTicks("1.3.6.1.2.1.1.3.0", 100),
		testsupport.OctetString("1.3.6.1.2.1.1.5.0", auditDevice),
	)
	for _, series := range seriesSet {
		objects = append(objects, testsupport.Integer(series.labels[promname.OIDLabel], series.value))
	}
	agent, err := testsupport.NewPollableAgent(objects...)
	if err != nil {
		t.Fatalf("start the SNMP agent: %v", err)
	}
	t.Cleanup(func() { _ = agent.Close() })
	host, portText, _ := strings.Cut(agent.Addr(), ":")
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("agent address %q: %v", agent.Addr(), err)
	}

	root := t.TempDir()
	uploaded := filepath.Join(root, "uploaded")
	if err = os.MkdirAll(uploaded, 0o755); err != nil {
		t.Fatalf("create upload directory: %v", err)
	}
	mibLoader, err := loader.New(&config.MIBConfig{
		StoragePath: filepath.Join(root, "mib.db"),
		Paths:       append(testsupport.MIBDirs("standard"), uploaded),
	})
	if err != nil {
		t.Fatalf("create MIB loader: %v", err)
	}
	t.Cleanup(func() { _ = mibLoader.Close() })

	a := &auditServer{
		prometheus: auditPrometheus(t), poller: auditPoller(t),
		agent: agent, agentHost: host, agentPort: port,
	}
	promClient := NewPrometheusClient(a.prometheus.URL)
	a.server, err = NewServer(Config{
		QueryFunc:       promClient.Query,
		MIBProvider:     &stubMIBProvider{detail: &MIBDetail{Name: auditModule}},
		MIBLoader:       mibLoader,
		DBPath:          filepath.Join(root, "webui.db"),
		MIBStoragePath:  root,
		PollerClient:    client.NewPollerClient(a.poller.URL, PollerRequestTimeout),
		PromClient:      promClient,
		GoNetmonBaseURL: a.poller.URL,
		AlarmRules:      []alarm.Rule{},
		Assets:          fstest.MapFS{"index.html": {Data: []byte("<title>go-netmon</title>")}},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = a.server.Close() })

	store := a.server.storage
	for _, module := range []struct{ name, source string }{
		{auditModule, auditMIB()}, {powerModule, powerMIB},
	} {
		path := filepath.Join(uploaded, module.name+".my")
		if err := os.WriteFile(path, []byte(module.source), 0o600); err != nil {
			t.Fatalf("write %s: %v", module.name, err)
		}
		if err := mibLoader.LoadModule(module.name); err != nil {
			t.Fatalf("load %s: %v", module.name, err)
		}
		if err := store.CreateMIB(ctx, &webuistorage.MIB{Name: module.name, FilePath: path}); err != nil {
			t.Fatalf("CreateMIB(%s): %v", module.name, err)
		}
	}
	for _, name := range []string{"access", "unused"} {
		if err := store.CreateDeviceProfile(ctx, &webuistorage.DeviceProfile{Name: name}); err != nil {
			t.Fatalf("CreateDeviceProfile(%s): %v", name, err)
		}
	}
	device := pollableDevice(auditDevice, host)
	device.Port = port
	if err := store.CreateDevice(ctx, device); err != nil {
		t.Fatalf("CreateDevice: %v", err)
	}
	for what, err := range map[string]error{
		"AssignMIBToDevice":     store.AssignMIBToDevice(ctx, 1, 1),
		"AssignMIBToProfile":    store.AssignMIBToProfile(ctx, 1, 1),
		"AssignProfileToDevice": store.AssignProfileToDevice(ctx, 1, 1),
	} {
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}

	// The first dashboard a server draws fills its catalog. The routes are
	// measured after that, and what the fill costs is counted here.
	a.server.RefreshCatalog(ctx)
	a.catalogFill = a.prometheus.requests.Load()
	a.reset()
	return a
}

func (a *auditServer) reset() {
	a.prometheus.reset()
	a.poller.reset()
}

// auditAccess is the SNMP settings of a request body: the ones the agent
// answers and this build accepts.
func auditAccess() string {
	access := testsupport.PollableAccess()
	return fmt.Sprintf(`"snmp_version":%q,"community":%q,"username":%q,`+
		`"auth_protocol":%q,"auth_password":%q,"priv_protocol":%q,"priv_password":%q`,
		access.SNMPVersion, access.Community, access.Username,
		access.AuthProtocol, access.AuthPassword, access.PrivProtocol, access.PrivPassword)
}

// request builds the request a call describes, with the fixture's own values
// in place of the {names} its body holds.
func (a *auditServer) request(t *testing.T, call auditCall) *http.Request {
	t.Helper()

	method, _, _ := strings.Cut(call.row, " ")
	switch call.body {
	case "{module}":
		// A third module, so that this is an import and not a replacement.
		source := strings.NewReplacer("TEST-SENSOR", "TEST-UPLOAD", "testSensor", "testUpload", "99999", "99996").
			Replace(sensorMIB)
		return createMIBUploadRequest(t, "TEST-UPLOAD-MIB.my", []byte(source))
	case "{bundle}":
		rec := httptest.NewRecorder()
		a.server.router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/config/export", http.NoBody))
		if rec.Code != http.StatusOK {
			t.Fatalf("export for the import: status %d: %s", rec.Code, rec.Body)
		}
		a.reset()
		r := httptest.NewRequest(method, call.path, bytes.NewReader(rec.Body.Bytes()))
		r.Header.Set("Content-Type", "application/gzip")
		return r
	}

	body := strings.NewReplacer(
		"{agent-host}", a.agentHost, "{agent-port}", strconv.Itoa(a.agentPort),
		"{access}", auditAccess()).Replace(call.body)
	var reader io.Reader = http.NoBody
	if body != "" {
		reader = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, call.path, reader)
	r.Header.Set("Content-Type", "application/json")
	return r
}

// send makes the call and fails the test unless it succeeds: the cost of a
// request that was refused is not the cost of the route.
func (a *auditServer) send(t *testing.T, call auditCall) *httptest.ResponseRecorder {
	t.Helper()

	r := a.request(t, call)
	rec := httptest.NewRecorder()
	a.server.router.ServeHTTP(rec, r)
	if rec.Code < 200 || rec.Code > 299 {
		t.Fatalf("status %d: %.300s", rec.Code, rec.Body)
	}
	return rec
}

var (
	auditRouteCell = regexp.MustCompile("^`((?:GET|POST|PUT|DELETE) /[^`]*)`(?: \\(`([^`]+)`\\))?$")
	routePattern   = regexp.MustCompile(`\{(\w+):[^}]*\}`)
)

// readAudit reads the route tables under auditHeading. A table row is a route
// when its first cell is a method and path in backquotes.
func readAudit(t *testing.T) []auditRow {
	t.Helper()

	document, err := os.ReadFile(auditDocument)
	if err != nil {
		t.Fatalf("read the endpoint audit: %v", err)
	}

	var rows []auditRow
	seen := map[string]bool{}
	_, section, found := strings.Cut(string(document), auditHeading)
	if !found {
		t.Fatalf("no section %q in %s", strings.TrimSpace(auditHeading), auditDocument)
	}
	section, _, _ = strings.Cut(section, "\n## ")
	for _, line := range strings.Split(section, "\n") {
		cells := strings.Split(strings.Trim(line, "| "), " | ")
		match := auditRouteCell.FindStringSubmatch(cells[0])
		if match == nil {
			continue
		}
		if len(cells) != auditCells {
			t.Fatalf("the audit row for %s has %d cells, want %d", cells[0], len(cells), auditCells)
		}

		row := auditRow{
			name: match[1], class: cells[1],
			prometheus: cells[2], poller: cells[3], snmp: cells[4],
		}
		row.route, _, _ = strings.Cut(match[1], "?")
		if match[2] != "" {
			row.name += " (" + match[2] + ")"
		}
		if seen[row.name] {
			t.Errorf("the audit lists %s twice", row.name)
		}
		seen[row.name] = true
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		t.Fatalf("no route table in %s", auditDocument)
	}
	return rows
}

// registeredRoutes lists what the server's router serves, as "METHOD /path"
// with the patterns of the path variables left out.
func registeredRoutes(t *testing.T, router *mux.Router) map[string]bool {
	t.Helper()

	registered := map[string]bool{}
	err := router.Walk(func(route *mux.Route, _ *mux.Router, _ []*mux.Route) error {
		if route.GetHandler() == nil {
			return nil // the /api subrouter itself
		}
		template, err := route.GetPathTemplate()
		if err != nil {
			return err
		}
		methods, err := route.GetMethods()
		if err != nil {
			// A route without a method matcher answers any; both the
			// WebSocket and the static files are read with GET.
			methods = []string{http.MethodGet}
		}
		for _, method := range methods {
			registered[method+" "+routePattern.ReplaceAllString(template, "{$1}")] = true
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk the router: %v", err)
	}
	return registered
}

// TestEveryRouteIsAudited checks that the audit and the router name the same
// routes: one added without a row, or a row left behind by one removed, fails.
func TestEveryRouteIsAudited(t *testing.T) {
	registered := registeredRoutes(t, newAuditServer(t).server.router)

	audited := map[string]bool{}
	exercised := map[string]bool{routeWebSocket: true}
	for _, call := range auditCalls {
		exercised[call.row] = true
	}
	for _, row := range readAudit(t) {
		audited[row.route] = true
		if !registered[row.route] {
			t.Errorf("the audit lists %s, which the server does not register", row.route)
		}
		if !exercised[row.name] {
			t.Errorf("no request exercises the audit row %s", row.name)
		}
	}
	for route := range registered {
		if !audited[route] {
			t.Errorf("%s is registered but has no row in %s", route, auditDocument)
		}
	}
}

// TestARouteMakesTheRequestsItsAuditStates sends every audited request and
// compares what reached Prometheus and the poller with the row.
//
// Each request gets a server of its own, so that one route's writes are not
// another's starting state. Run with -v, it logs the figures the document
// states.
func TestARouteMakesTheRequestsItsAuditStates(t *testing.T) {
	rows := map[string]auditRow{}
	for _, row := range readAudit(t) {
		rows[row.name] = row
	}
	var figures strings.Builder

	for _, call := range auditCalls {
		t.Run(call.row, func(t *testing.T) {
			row, ok := rows[call.row]
			if !ok {
				t.Fatalf("no row for %s in %s", call.row, auditDocument)
			}
			wantPrometheus, wantPoller := auditCount(t, row.prometheus), auditCount(t, row.poller)

			a := newAuditServer(t)
			if a.catalogFill != auditCatalogReads {
				t.Errorf("filling the catalog took %d queries, want the %d the audit states",
					a.catalogFill, auditCatalogReads)
			}
			reply := a.send(t, call)

			if call.background {
				a.prometheus.settle(wantPrometheus)
			}
			if got := a.prometheus.requests.Load(); got != wantPrometheus {
				t.Errorf("%d Prometheus requests, the audit states %d", got, wantPrometheus)
			}
			if got := a.poller.requests.Load(); got != wantPoller {
				t.Errorf("%d poller requests, the audit states %d", got, wantPoller)
			}

			if source, live := strings.CutPrefix(row.class, "live: "); live {
				reached := map[string]bool{
					"prometheus": a.prometheus.requests.Load() > 0,
					"snmp":       a.agent.Requests() > 0,
					"storage":    true,
				}
				if !reached[source] {
					t.Errorf("the audit states class %q, and nothing reached that source", row.class)
				}
				if source != "storage" && call.answer == "" {
					t.Errorf("a %s route needs a text its answer must hold", row.class)
				}
			} else if row.class != "state" {
				t.Errorf("class %q is neither state nor live", row.class)
			}
			if !strings.Contains(reply.Body.String(), call.answer) {
				t.Errorf("the reply does not hold %q: %.300s", call.answer, reply.Body)
			}

			fmt.Fprintf(&figures, "\n%s | prometheus %d, %d B | poller %d, %d B | snmp %d | reply %d B",
				call.row, a.prometheus.requests.Load(), a.prometheus.bytes.Load(),
				a.poller.requests.Load(), a.poller.bytes.Load(), a.agent.Requests(), reply.Body.Len())
		})
	}
	t.Logf("the figures the audit states:%s", &figures)
}

// auditCount reads a request count out of a cell of the audit.
func auditCount(t *testing.T, cell string) int64 {
	t.Helper()

	count, err := strconv.ParseInt(cell, 10, 64)
	if err != nil {
		t.Fatalf("the audit states %q requests, want a number", cell)
	}
	return count
}

// TestOnlyTheSNMPRoutesContactADevice checks that a page load cannot reach a
// device: four routes send it a datagram, and each of them does.
func TestOnlyTheSNMPRoutesContactADevice(t *testing.T) {
	contacts := map[string]bool{
		"POST /api/devices/{id}/test-snmp": true,
		"POST /api/snmp/test":              true,
		"GET /api/devices/{id}/walk":       true,
		"POST /api/snmp/walk":              true,
	}

	for _, row := range readAudit(t) {
		if stated := row.snmp != "0"; stated != contacts[row.name] && row.name != routeWebSocket {
			t.Errorf("the audit states %q datagrams for %s", row.snmp, row.name)
		}
	}
	for _, call := range auditCalls {
		t.Run(call.row, func(t *testing.T) {
			a := newAuditServer(t)
			a.send(t, call)

			sent := a.agent.Requests()
			if contacts[call.row] && sent == 0 {
				t.Error("no datagram reached the device")
			}
			if !contacts[call.row] && sent != 0 {
				t.Errorf("%d datagrams reached the device", sent)
			}
		})
	}
}
