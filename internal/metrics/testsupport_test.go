package metrics

import (
	"time"

	"github.com/jeremyhahn/go-netmon/internal/snmp"
)

// Helpers for building a TableIndexCache whose published index is stated
// directly, for tests about label extraction and naming that have no reason to
// stand up a MIB store.

// publishIndex installs sweep as the cache's published MIB-derived index,
// exactly as Refresh would after reading it from the store.
func (c *TableIndexCache) publishIndex(sweep *mibSweep) {
	c.buildMu.Lock()
	defer c.buildMu.Unlock()

	c.sweep = sweep
	c.publishLocked()
}

// newTestCache returns a cache with no MIB store whose published index
// describes tables, with columns mapping each table's entry OID to the column
// OIDs that belong to it.
func newTestCache(tables []*TableIndexInfo, columns map[string][]string) *TableIndexCache {
	cache := &TableIndexCache{}

	set := newTableSet()
	for _, tableInfo := range tables {
		// add normalizes EntryOID in place, so the caller's key has to be
		// read first.
		set.add(tableInfo, columns[tableInfo.EntryOID])
	}

	cache.publishIndex(&mibSweep{
		tables:        set,
		statusColumns: make(map[string][]statusColumnInfo),
	})

	return cache
}

// ConvertSNMPResultsToSamples converts SNMP results to metric samples.
//
// It is the conversion without a MIB, kept for tests. It has no access to MIB metadata, so every sample is named after its raw
// instance OID. Use ConvertSNMPResultsWithTableIndexes, which resolves names
// against the MIB store, for anything exported to Prometheus.
func ConvertSNMPResultsToSamples(deviceName string, results []*snmp.Result, extraLabels map[string]string) []*Sample {
	samples := make([]*Sample, 0, len(results))
	systemInfo := make(map[string]string) // Collect system text values

	for _, result := range results {
		// Try numeric value first
		value, err := result.GetFloat64Value()
		if err != nil {
			// Not a reading. It may still be one of the system scalars that
			// snmp_system_info reports as labels.
			recordSystemInfo(systemInfo, result)
			continue
		}

		labels := newInstanceLabels(deviceName, result.OID)
		mergeExtraLabels(deviceName, labels, extraLabels)

		metricName, _ := resolveMetricName(nil, result.OID)

		samples = append(samples, &Sample{
			Name:      metricName,
			Labels:    labels,
			Value:     value,
			Timestamp: result.Timestamp,
		})
	}

	if len(systemInfo) > 0 {
		samples = append(samples, newSystemInfoSample(deviceName, systemInfo, extraLabels, pollTimestamp(results)))
	}

	return samples
}

// len reports how many distinct metric names are currently published.
func (p *publishedMetrics) len() int {
	if p == nil {
		return 0
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.lastSeen)
}

// empty reports whether the poll carries nothing worth publishing.
func (p *pollSensors) empty() bool {
	return p == nil || (len(p.metadata) == 0 && len(p.names) == 0 && len(p.descrs) == 0)
}

// LastSuccessfulFlush returns the time of the most recent successful flush
// to the remote write endpoint, and false if no flush has ever succeeded.
func (e *PrometheusExporter) LastSuccessfulFlush() (time.Time, bool) {
	nanos := e.lastSuccessUnixNano.Load()
	if nanos == 0 {
		return time.Time{}, false
	}
	return time.Unix(0, nanos), true
}

// Stalled reports whether the exporter has received samples but has not
// completed a successful flush within its stall threshold.
func (e *PrometheusExporter) Stalled() bool {
	return e.stalled.Load()
}
