package builder

import (
	"fmt"
	"strings"

	"github.com/jeremyhahn/go-netmon/internal/grafana"
	"github.com/jeremyhahn/go-netmon/internal/mib"
	"github.com/jeremyhahn/go-netmon/internal/promname"
)

// defaultRateInterval is the rate() window when a caller gives none.
const defaultRateInterval = "5m"

// QueryBuilder builds Prometheus queries for SNMP metrics
type QueryBuilder struct {
	metricPrefix string
	deviceLabel  string
}

// NewQueryBuilder creates a new query builder with default settings
func NewQueryBuilder(metricPrefix string) *QueryBuilder {
	if metricPrefix == "" {
		metricPrefix = promname.Prefix
	}
	return &QueryBuilder{
		metricPrefix: metricPrefix,
		deviceLabel:  promname.DeviceLabel,
	}
}

// BuildQuery generates a PromQL query for an OID based on its type
func (qb *QueryBuilder) BuildQuery(oid *mib.OIDMetadata) string {
	if oid.IsCounter() {
		return qb.BuildRateQuery(oid, defaultRateInterval)
	}
	return qb.BuildTableColumnQuery(oid)
}

// BuildScalarQuery builds a query target for scalar OIDs
func (qb *QueryBuilder) BuildScalarQuery(oid *mib.OIDMetadata, useDeviceVariable bool) grafana.Target {
	return grafana.Target{
		Expr:         qb.selector(oid, qb.deviceFilters(useDeviceVariable)),
		RefID:        "A",
		LegendFormat: qb.buildLegendFormat(oid, false),
		Instant:      true,
	}
}

// BuildCounterQuery builds a rate() query target for counter types
func (qb *QueryBuilder) BuildCounterQuery(oid *mib.OIDMetadata, useDeviceVariable bool, rateInterval string) grafana.Target {
	return qb.rateTarget(oid, qb.deviceFilters(useDeviceVariable), rateInterval, qb.buildLegendFormat(oid, false))
}

// BuildGaugeQuery builds a query target for gauge types
func (qb *QueryBuilder) BuildGaugeQuery(oid *mib.OIDMetadata, useDeviceVariable bool) grafana.Target {
	return qb.BuildScalarQuery(oid, useDeviceVariable)
}

// BuildTableColumnQuery generates a query for a specific table column. Every
// row of the column shares the column's metric name, so the selector is a plain
// name and the rows are told apart by their index labels.
func (qb *QueryBuilder) BuildTableColumnQuery(column *mib.OIDMetadata) string {
	return qb.selector(column, qb.deviceFilters(true))
}

// BuildColumnQuery builds a query target for table columns
func (qb *QueryBuilder) BuildColumnQuery(oid *mib.OIDMetadata, useDeviceVariable, _ bool) grafana.Target {
	filters := qb.columnFilters(oid, useDeviceVariable)
	expr := qb.selector(oid, filters)
	if oid.IsCounter() {
		expr = qb.rateExpr(oid, filters, defaultRateInterval)
	}

	return grafana.Target{
		Expr:         expr,
		RefID:        "A",
		LegendFormat: qb.buildLegendFormatWithOID(),
		Range:        true,
	}
}

// BuildTableCounterQuery builds a rate query target for table counter columns
func (qb *QueryBuilder) BuildTableCounterQuery(oid *mib.OIDMetadata, useDeviceVariable, _ bool, rateInterval string) grafana.Target {
	return qb.rateTarget(oid, qb.columnFilters(oid, useDeviceVariable), rateInterval, qb.buildLegendFormatWithOID())
}

// BuildRateQuery generates a rate query with custom interval
func (qb *QueryBuilder) BuildRateQuery(oid *mib.OIDMetadata, interval string) string {
	return qb.rateExpr(oid, qb.deviceFilters(true), interval)
}

// selector returns the object's metric with the given label matchers.
func (qb *QueryBuilder) selector(oid *mib.OIDMetadata, filters []string) string {
	return fmt.Sprintf("%s{%s}", qb.metricName(oid), strings.Join(filters, ","))
}

// rateExpr returns the per-second rate of a counter, in bits for an octet counter.
func (qb *QueryBuilder) rateExpr(oid *mib.OIDMetadata, filters []string, interval string) string {
	expr := fmt.Sprintf("rate(%s[%s])", qb.selector(oid, filters), interval)
	if qb.isOctetCounter(oid) {
		expr = fmt.Sprintf("(%s) * 8", expr)
	}
	return expr
}

// rateTarget returns a range query target for the rate of a counter.
func (qb *QueryBuilder) rateTarget(oid *mib.OIDMetadata, filters []string, interval, legend string) grafana.Target {
	if interval == "" {
		interval = defaultRateInterval
	}
	return grafana.Target{
		Expr:         qb.rateExpr(oid, filters, interval),
		RefID:        "A",
		LegendFormat: legend,
		Range:        true,
		Interval:     interval,
	}
}

// buildLegendFormat creates a legend format string (internal version)
func (qb *QueryBuilder) buildLegendFormat(oid *mib.OIDMetadata, includeIndex bool) string {
	parts := []string{}

	parts = append(parts, fmt.Sprintf("{{%s}}", qb.deviceLabel))

	if includeIndex {
		parts = append(parts, "{{index}}")
	}

	// Add OID name for clarity
	if oid.Name != "" {
		parts = append(parts, oid.Name)
	}

	return strings.Join(parts, " - ")
}

// buildLegendFormatWithOID creates a legend format using the OID label from metrics
func (qb *QueryBuilder) buildLegendFormatWithOID() string {
	// Use the interface name if available (ifname label), otherwise show the interface index
	// Format: "device - ifname [ifindex]"
	// Grafana uses simple mustache syntax, not Go template conditionals
	return fmt.Sprintf("{{%s}} - {{ifname}} [{{ifindex}}]", qb.deviceLabel)
}

// deviceFilters returns the device label matcher, or none.
func (qb *QueryBuilder) deviceFilters(useDeviceVariable bool) []string {
	if !useDeviceVariable {
		return nil
	}
	return []string{fmt.Sprintf(`%s=~"$%s"`, qb.deviceLabel, qb.deviceLabel)}
}

// columnFilters returns the label matchers that select a panel's rows, including the interface variable.
func (qb *QueryBuilder) columnFilters(oid *mib.OIDMetadata, useDeviceVariable bool) []string {
	filters := qb.deviceFilters(useDeviceVariable)
	if oid.IsColumn {
		filters = append(filters, `ifname=~"$interface"`)
	}
	return filters
}

// metricName returns the exporter's metric name for an object, derived from its name, never its OID.
func (qb *QueryBuilder) metricName(oid *mib.OIDMetadata) string {
	return promname.NameWithPrefix(qb.metricPrefix, oid.Name)
}

// isOctetCounter returns true if this is a byte counter (should convert to bits)
func (qb *QueryBuilder) isOctetCounter(oid *mib.OIDMetadata) bool {
	if !oid.IsCounter() {
		return false
	}
	name := strings.ToLower(oid.Name)
	return strings.Contains(name, "octet") ||
		strings.Contains(name, "byte") ||
		strings.Contains(name, "hcin") ||
		strings.Contains(name, "hcout")
}

// ObjectMetricName returns the Prometheus metric name of a MIB object, for
// callers outside this package that need to name a series without building a
// whole query. An empty prefix means the exporter's own.
//
// It takes the object's name rather than its OID because that is what the
// exporter names a metric after. An OID alone cannot answer the question: it
// takes the loaded MIBs to say which object an OID belongs to.
func ObjectMetricName(objectName, prefix string) string {
	return promname.NameWithPrefix(prefix, objectName)
}
