package cli

import (
	"context"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jeremyhahn/go-netmon/internal/mib"
	"github.com/jeremyhahn/go-netmon/internal/promname"
	"github.com/jeremyhahn/go-netmon/internal/snmpoid"
	"github.com/jeremyhahn/go-netmon/pkg/client"
)

// instanceOIDFromLabels returns a series' instance OID from its oid label, else decodes the metric name.
func instanceOIDFromLabels(labels map[string]string) string {
	if oid := snmpoid.TrimOID(strings.TrimSpace(labels[promname.OIDLabel])); oid != "" {
		return oid
	}
	return oidFromMetricName(labels[seriesNameLabel])
}

// oidFromMetricName inverts a raw-OID metric name (snmp__1_3_6 -> 1.3.6), or returns "" when the name is not OID-derived.
func oidFromMetricName(metric string) string {
	rest, ok := strings.CutPrefix(metric, snmpMetricPrefix)
	if !ok {
		return ""
	}
	rest = strings.TrimPrefix(rest, "_")
	if rest == "" {
		return ""
	}

	components := strings.Split(rest, "_")
	for _, c := range components {
		if !isDigits(c) {
			return ""
		}
	}
	return strings.Join(components, ".")
}

// isDigits reports whether s is a non-empty run of decimal digits.
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// oidIndex resolves an OID to its defining MIB object by longest prefix; the rest is the instance.
type oidIndex struct {
	objects map[string]client.MIBObject

	// indexColumns maps a row's OID to its INDEX column names, in INDEX order.
	indexColumns map[string][]string
}

// newOIDIndex builds an index over a device's MIB objects. Objects are keyed
// by OID with the leading dot normalized away, so an index built from one
// source can answer lookups from another.
func newOIDIndex(objects []client.MIBObject) *oidIndex {
	ix := &oidIndex{
		objects:      make(map[string]client.MIBObject, len(objects)),
		indexColumns: make(map[string][]string),
	}
	for _, obj := range objects {
		key := snmpoid.TrimOID(strings.TrimSpace(obj.OID))
		if key == "" {
			continue
		}
		// Two modules can define the same OID. Keeping the first definition
		// makes the label depend on the module order rather than on map
		// iteration, so successive frames render the same name.
		if _, taken := ix.objects[key]; !taken {
			ix.objects[key] = obj
		}
		// A conceptual row carries its INDEX clause; nothing else does.
		if len(obj.Index) > 0 {
			if _, taken := ix.indexColumns[key]; !taken {
				ix.indexColumns[key] = obj.Index
			}
		}
	}
	return ix
}

// rowIndexColumns returns the INDEX columns of obj's row (its parent OID), or nil.
func (ix *oidIndex) rowIndexColumns(obj client.MIBObject) []string {
	if !obj.IsColumn {
		return nil
	}
	return ix.indexColumns[parentOID(snmpoid.TrimOID(strings.TrimSpace(obj.OID)))]
}

// parentOID drops an OID's last sub-identifier, or returns "" when there is
// nothing left to drop.
func parentOID(oid string) string {
	cut := strings.LastIndex(oid, ".")
	if cut <= 0 {
		return ""
	}
	return oid[:cut]
}

// lookup returns the object whose OID is the longest whole-sub-identifier prefix of oid, and the leftover instance.
func (ix *oidIndex) lookup(oid string) (client.MIBObject, string, bool) {
	normalized := snmpoid.TrimOID(strings.TrimSpace(oid))
	if normalized == "" {
		return client.MIBObject{}, "", false
	}

	components := strings.Split(normalized, ".")
	for i := len(components); i > 0; i-- {
		if obj, ok := ix.objects[strings.Join(components[:i], ".")]; ok {
			return obj, strings.Join(components[i:], "."), true
		}
	}
	return client.MIBObject{}, "", false
}

// Describe names a series the way a MIB browser would and returns the metadata
// needed to format its value, e.g. "ifInOctets[10]" for a sample of
// .1.3.6.1.2.1.2.2.1.10.10.
//
// It takes the whole label set because the instance is a label, not part of the
// name: the exporter names a metric after the MIB object and puts the row index
// in labels, so snmp_ifInOctets alone says nothing about which interface a
// sample belongs to. The exact instance comes from the "oid" label, which names
// the object; the row's identity comes from the index labels beside it, which
// the exporter has already decoded -- "203.0.113.218" rather than the 4.203.0.113.218
// the OID carries. Which labels those are is read from the MIB's INDEX clause
// and not guessed, so the enrichment labels the exporter adds alongside them --
// ifname, ifdescr, ifalias and the rest -- are never mistaken for part of the
// row.
//
// The reported ok is false when the series is not OID-derived or when no loaded
// MIB defines it; the label is then the series' full PromQL identity, so a
// caller can render every row without a second code path.
func (ix *oidIndex) Describe(labels map[string]string) (string, *mib.OIDMetadata, bool) {
	if ix == nil {
		return formatSeries(labels), nil, false
	}
	oid := instanceOIDFromLabels(labels)
	if oid == "" {
		return formatSeries(labels), nil, false
	}
	obj, instance, ok := ix.lookup(oid)
	if !ok {
		return formatSeries(labels), nil, false
	}
	return instanceLabel(obj, instance, labels, ix.rowIndexColumns(obj)), objectMetadata(obj), true
}

// instanceLabel names one instance of an object: scalars drop .0, columns render their decoded index or raw sub-identifiers.
func instanceLabel(
	obj client.MIBObject,
	instance string,
	labels map[string]string,
	indexColumns []string,
) string {
	if instance == "" || (instance == "0" && !obj.IsColumn) {
		return obj.Name
	}
	if decoded := decodedIndex(indexColumns, labels); decoded != "" {
		return obj.Name + "[" + decoded + "]"
	}
	return obj.Name + "[" + instance + "]"
}

// decodedIndex renders a row's index from the exporter's decoded INDEX labels, or "" if any column is undecoded.
func decodedIndex(columns []string, labels map[string]string) string {
	if len(columns) == 0 {
		return ""
	}

	parts := make([]string, 0, len(columns))
	for _, column := range columns {
		value := labels[promname.IndexLabel(column)]
		if value == "" {
			return ""
		}
		if len(columns) == 1 {
			parts = append(parts, value)
			continue
		}
		parts = append(parts, column+"="+value)
	}
	return strings.Join(parts, ",")
}

// objectMetadata converts an API MIB object to the metadata mib.FormatValue
// reads, which is how the CLI renders values exactly as the web UI does.
func objectMetadata(obj client.MIBObject) *mib.OIDMetadata {
	return &mib.OIDMetadata{
		OID:         obj.OID,
		Name:        obj.Name,
		Type:        obj.Type,
		Access:      obj.Access,
		Status:      obj.Status,
		Description: obj.Description,
		Units:       obj.Unit,
		DisplayHint: obj.DisplayHint,
		EnumValues:  obj.EnumValues,
		IsTable:     obj.IsTable,
		IsColumn:    obj.IsColumn,
		IsScalar:    obj.IsScalar,
		IsIndex:     obj.IsIndex,
		TableOID:    obj.TableOID,
		Pollable:    obj.Pollable,
	}
}

// maxInt64Float bounds the values that can be converted to an int64. Anything
// larger is beyond both int64 and a Counter64, so it cannot be an SNMP value.
const maxInt64Float = 9.2e18

// formatSeriesValue renders a sample with MIB metadata: enum labels, TimeTicks durations and UNITS.
func formatSeriesValue(meta *mib.OIDMetadata, value float64) string {
	if meta == nil || value != math.Trunc(value) || math.Abs(value) >= maxInt64Float {
		return formatValue(value)
	}
	return mib.FormatValueWithUnits(meta, int64(value))
}

// The wait before a MIB that failed twice or more is asked for again: it starts
// at mibRetryWait and doubles up to maxMIBRetryWait.
const (
	mibRetryWait    = 5 * time.Second
	maxMIBRetryWait = time.Minute
)

// mibFetchConcurrency bounds concurrent MIB module fetches.
const mibFetchConcurrency = 6

// deviceModules holds the MIBs fetched for one device, keyed by MIB ID.
type deviceModules struct {
	// mu is held while the device's MIBs are fetched, so that two frames of one
	// device do not ask for the same MIB. Other devices do not wait for it.
	mu      sync.Mutex
	objects map[int64][]client.MIBObject
	retries map[int64]mibRetry
}

// mibRetry says when a MIB that failed is asked for again.
type mibRetry struct {
	wait time.Duration
	at   time.Time
}

// after returns the retry that follows one more failure at now. The first
// failure is tried again on the next frame, later ones after a growing wait.
func (r mibRetry) after(now time.Time, failedBefore bool) mibRetry {
	if !failedBefore {
		return mibRetry{at: now}
	}
	wait := min(max(2*r.wait, mibRetryWait), maxMIBRetryWait)
	return mibRetry{wait: wait, at: now.Add(wait)}
}

// now reads the clock the retries of a failed MIB are timed with.
func (e *Env) now() time.Time {
	if e.clock != nil {
		return e.clock()
	}
	return time.Now()
}

// cachedOIDIndex returns a device's complete index, or nil and the MIBs fetched so far.
func (e *Env) cachedOIDIndex(deviceID int64) (*oidIndex, *deviceModules) {
	e.oidMu.Lock()
	defer e.oidMu.Unlock()

	if ix, ok := e.oidIndexes[deviceID]; ok {
		return ix, nil
	}
	modules, ok := e.oidModules[deviceID]
	if !ok {
		modules = &deviceModules{
			objects: make(map[int64][]client.MIBObject),
			retries: make(map[int64]mibRetry),
		}
		if e.oidModules == nil {
			e.oidModules = make(map[int64]*deviceModules)
		}
		e.oidModules[deviceID] = modules
	}
	return nil, modules
}

// deviceOIDIndex returns a device's OID index. A complete index is cached for the
// process; for a partial one only the MIBs that are missing are fetched next time.
func (e *Env) deviceOIDIndex(ctx context.Context, api *client.Client, deviceID int64) *oidIndex {
	ix, modules := e.cachedOIDIndex(deviceID)
	if ix != nil {
		return ix
	}

	modules.mu.Lock()
	defer modules.mu.Unlock()
	// Another frame may have completed the index while this one waited.
	if ix, _ = e.cachedOIDIndex(deviceID); ix != nil {
		return ix
	}

	objects, complete := modules.fetch(ctx, api, deviceID, e.now)
	ix = newOIDIndex(objects)
	if !complete {
		return ix
	}

	e.oidMu.Lock()
	defer e.oidMu.Unlock()
	if e.oidIndexes == nil {
		e.oidIndexes = make(map[int64]*oidIndex)
	}
	e.oidIndexes[deviceID] = ix
	delete(e.oidModules, deviceID)
	return ix
}

// fetch collects the objects of every MIB the device polls, in the order of the
// device's list, asking only for those it does not hold and that are due. It
// skips modules that fail to load and reports whether it has every one. The
// caller holds d.mu.
func (d *deviceModules) fetch(
	ctx context.Context,
	api *client.Client,
	deviceID int64,
	now func() time.Time,
) ([]client.MIBObject, bool) {
	mibs, err := api.DeviceMIBs(ctx, deviceID)
	if err != nil || mibs == nil {
		return nil, false
	}

	d.load(ctx, api, d.due(mibs.AllMIBs, now()), now)

	var objects []client.MIBObject
	complete := true
	for _, m := range mibs.AllMIBs {
		module, ok := d.objects[m.ID]
		if !ok {
			complete = false
			continue
		}
		objects = append(objects, module...)
	}
	return objects, complete
}

// due returns the IDs of the MIBs to ask for now, each one once.
func (d *deviceModules) due(mibs []client.AssignedMIB, now time.Time) []int64 {
	var ids []int64
	for _, m := range mibs {
		if _, ok := d.objects[m.ID]; ok || slices.Contains(ids, m.ID) {
			continue
		}
		if now.Before(d.retries[m.ID].at) {
			continue
		}
		ids = append(ids, m.ID)
	}
	return ids
}

// load fetches the MIBs with the given IDs and records each result.
func (d *deviceModules) load(
	ctx context.Context,
	api *client.Client,
	ids []int64,
	now func() time.Time,
) {
	// Each fetch owns one element, so the results need no locking.
	type result struct {
		detail *client.MIBDetail
		asked  bool
	}
	results := make([]result, len(ids))
	slots := make(chan struct{}, mibFetchConcurrency)
	var wg sync.WaitGroup

	for i, id := range ids {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()

			// The frame's time ran out before this MIB had its turn. That says
			// nothing about the MIB, so it does not have to wait.
			if ctx.Err() != nil {
				return
			}
			results[i].asked = true
			if detail, err := api.GetMIB(ctx, id); err == nil {
				results[i].detail = detail
			}
		})
	}
	wg.Wait()

	for i, id := range ids {
		switch r := results[i]; {
		case r.detail != nil:
			d.objects[id] = r.detail.Objects
			delete(d.retries, id)
		case r.asked:
			retry, failedBefore := d.retries[id]
			d.retries[id] = retry.after(now(), failedBefore)
		}
	}
}
