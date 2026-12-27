package builder_test

import (
	"fmt"

	"github.com/jeremyhahn/go-netmon/internal/grafana/builder"
)

func ExampleObjectMetricName() {
	// The exporter's own prefix.
	fmt.Println(builder.ObjectMetricName("sysUpTime", ""))

	// A caller-chosen prefix, and a name that has to be sanitized.
	fmt.Println(builder.ObjectMetricName("cpmCPUTotal-5sec", "netmon_"))

	// Output:
	// snmp_sysUpTime
	// netmon_cpmCPUTotal_5sec
}
