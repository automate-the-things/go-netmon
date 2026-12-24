// Copyright (c) 2026 Jeremy Hahn
// Copyright (c) 2026 Automate The Things, LLC
//
// This file is part of go-netmon.
//
// go-netmon is dual-licensed:
//
// 1. GNU Affero General Public License v3.0 (AGPL-3.0)
//    See LICENSE file or visit https://www.gnu.org/licenses/agpl-3.0.html
//
// 2. Commercial License
//    Contact licensing@automatethethings.com for commercial licensing options.

package metrics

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
