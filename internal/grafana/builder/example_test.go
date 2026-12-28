package builder_test

import (
	"fmt"

	"github.com/jeremyhahn/go-netmon/internal/grafana/builder"
	"github.com/jeremyhahn/go-netmon/internal/mib"
)

func ExampleQueryBuilder_BuildQuery() {
	qb := builder.NewQueryBuilder("")

	// Counter OID
	counterOID := &mib.OIDMetadata{
		OID:  "1.3.6.1.2.1.2.2.1.10",
		Name: "ifInOctets",
		Type: "Counter32",
	}
	fmt.Println(qb.BuildQuery(counterOID))

	// Gauge OID
	gaugeOID := &mib.OIDMetadata{
		OID:  "1.3.6.1.2.1.2.2.1.8",
		Name: "ifOperStatus",
		Type: "Integer32",
	}
	fmt.Println(qb.BuildQuery(gaugeOID))

	// Output:
	// (rate(snmp_ifInOctets{device=~"$device"}[5m])) * 8
	// snmp_ifOperStatus{device=~"$device"}
}

func ExampleObjectMetricName() {
	// The exporter's own prefix.
	fmt.Println(builder.ObjectMetricName("sysUpTime", ""))

	// A caller-chosen prefix, and a name that has to be sanitized.
	fmt.Println(builder.ObjectMetricName("cpmCPUTotal-5sec", "netmon_"))

	// Output:
	// snmp_sysUpTime
	// netmon_cpmCPUTotal_5sec
}
