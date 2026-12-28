package metrics

import (
	"slices"
	"sync"
	"testing"
)

// ifTable columns, two of them, walked across three interfaces. The entry OID
// is 1.3.6.1.2.1.2.2.1, the column follows it, and the rest is the row index.
var ifTableWalk = []string{
	"1.3.6.1.2.1.2.2.1.10.1", "1.3.6.1.2.1.2.2.1.16.1",
	"1.3.6.1.2.1.2.2.1.10.2", "1.3.6.1.2.1.2.2.1.16.2",
	"1.3.6.1.2.1.2.2.1.10.3", "1.3.6.1.2.1.2.2.1.16.3",
}

const ifEntryOID = "1.3.6.1.2.1.2.2.1"

// TestOIDLearner_SampleCountIsInstancesNotPolls verifies the sample count
// describes the table rather than the poll history: walking the same table ten
// times must not multiply it by ten. Consumers divide SampleCount by the number
// of columns to get a row count, which a cumulative counter made meaningless.
func TestOIDLearner_SampleCountIsInstancesNotPolls(t *testing.T) {
	learner := NewOIDLearner(nil)

	for range 10 {
		learner.LearnFromResponses(ifTableWalk)
	}

	table := learner.GetLearnedTable(ifEntryOID)
	if table == nil {
		t.Fatalf("table %s was not discovered", ifEntryOID)
	}
	if len(table.ColumnOIDs) != 2 {
		t.Fatalf("got %d columns, want 2", len(table.ColumnOIDs))
	}
	if table.SampleCount != 6 {
		t.Errorf("got SampleCount %d after 10 polls of a 3-row, 2-column table, want 6", table.SampleCount)
	}
	if rows := table.SampleCount / len(table.ColumnOIDs); rows != 3 {
		t.Errorf("derived %d rows, want 3", rows)
	}
}

// TestOIDLearner_SampleCountFollowsTableGrowth verifies new rows and new columns
// are still counted: the count is distinct, not frozen.
func TestOIDLearner_SampleCountFollowsTableGrowth(t *testing.T) {
	learner := NewOIDLearner(nil)
	learner.LearnFromResponses(ifTableWalk)

	// A fourth interface appears.
	learner.LearnFromResponses([]string{
		"1.3.6.1.2.1.2.2.1.10.4", "1.3.6.1.2.1.2.2.1.16.4",
	})

	table := learner.GetLearnedTable(ifEntryOID)
	if table == nil {
		t.Fatalf("table %s was not discovered", ifEntryOID)
	}
	if table.SampleCount != 8 {
		t.Errorf("got SampleCount %d for a 4-row, 2-column table, want 8", table.SampleCount)
	}
	if rows := table.SampleCount / len(table.ColumnOIDs); rows != 4 {
		t.Errorf("derived %d rows, want 4", rows)
	}
}

// TestOIDLearner_MultiPartIndexCountsOneRow verifies a compound index counts as
// a single row, not as one row per sub-identifier.
func TestOIDLearner_MultiPartIndexCountsOneRow(t *testing.T) {
	learner := NewOIDLearner(nil)

	// A BGP-style table indexed by peer address: entry 1.3.6.1.2.1.15.3.1,
	// two columns, two peers.
	learner.LearnFromResponses([]string{
		"1.3.6.1.2.1.15.3.1.2.198.51.100.101", "1.3.6.1.2.1.15.3.1.3.198.51.100.101",
		"1.3.6.1.2.1.15.3.1.2.198.51.100.102", "1.3.6.1.2.1.15.3.1.3.198.51.100.102",
	})

	table := learner.GetLearnedTable("1.3.6.1.2.1.15.3.1")
	if table == nil {
		t.Fatal("table 1.3.6.1.2.1.15.3.1 was not discovered")
	}
	if rows := table.SampleCount / len(table.ColumnOIDs); rows != 2 {
		t.Errorf("derived %d rows from a 2-peer table, want 2", rows)
	}
}

// TestOIDLearner_RejectsUnusableOIDs verifies malformed and too-short input is
// ignored rather than turned into bogus tables or a panic. SNMP walks return
// scalars, empty varbinds and vendor OIDs of every shape.
func TestOIDLearner_RejectsUnusableOIDs(t *testing.T) {
	learner := NewOIDLearner(nil)

	learner.LearnFromResponses([]string{
		"",                     // empty varbind
		".",                    // nothing but a separator
		"1.3.6.1.2.1.1.1.0",    // scalar, too short to be a table
		"not.an.oid.at.all",    // non-numeric
		"1.3.6.1.2.1.2.2.1.10", // a column with no instance
	})

	if tables := learner.GetAllLearnedTables(); len(tables) != 0 {
		t.Errorf("discovered %d tables from unusable input, want 0", len(tables))
	}
	if got := learner.GetLearnedTable("1.3.6.1.2.1.1.1"); got != nil {
		t.Errorf("got table %+v for a scalar OID, want nil", got)
	}
}

// TestOIDLearner_SingleColumnIsNotATable verifies one column, however many rows,
// is not reported as a table: the row count would be indistinguishable from a
// list of scalars.
func TestOIDLearner_SingleColumnIsNotATable(t *testing.T) {
	learner := NewOIDLearner(nil)

	learner.LearnFromResponses([]string{
		"1.3.6.1.2.1.2.2.1.10.1",
		"1.3.6.1.2.1.2.2.1.10.2",
		"1.3.6.1.2.1.2.2.1.10.3",
	})

	if got := learner.GetLearnedTable(ifEntryOID); got != nil {
		t.Errorf("got table %+v for a single column, want nil", got)
	}
}

// learnedTableReaders are the two ways to read a learned table.
var learnedTableReaders = map[string]func(*OIDLearner) *LearnedTableInfo{
	"GetLearnedTable": func(l *OIDLearner) *LearnedTableInfo {
		return l.GetLearnedTable(ifEntryOID)
	},
	"GetAllLearnedTables": func(l *OIDLearner) *LearnedTableInfo {
		return l.GetAllLearnedTables()[ifEntryOID]
	},
}

// newIfIndexCache returns a cache that names the index of ifTable.
func newIfIndexCache() *TableIndexCache {
	return newTestCache([]*TableIndexInfo{{
		TableOID:   "1.3.6.1.2.1.2.2",
		EntryOID:   ifEntryOID,
		IndexNames: []string{"ifIndex"},
		IndexTypes: []string{"Integer32"},
	}}, nil)
}

// TestOIDLearner_ReturnedTableIsReadableDuringMerge reads a returned table
// while the learner merges MIB metadata into its own; it needs -race to fail.
func TestOIDLearner_ReturnedTableIsReadableDuringMerge(t *testing.T) {
	for name, read := range learnedTableReaders {
		t.Run(name, func(t *testing.T) {
			learner := NewOIDLearner(nil)
			learner.LearnFromResponses(ifTableWalk)
			cache := newIfIndexCache()

			table := read(learner)
			if table == nil {
				t.Fatalf("table %s was not discovered", ifEntryOID)
			}

			var wg sync.WaitGroup
			wg.Go(func() { learner.MergeWithMIBMetadata(cache) })
			if got := table.Source; got != "learned" {
				t.Errorf("Source = %q in a table read before the merge, want %q", got, "learned")
			}
			if len(table.IndexNames) != 0 {
				t.Errorf("IndexNames = %v in a table read before the merge, want none", table.IndexNames)
			}
			wg.Wait()
		})
	}
}

// TestOIDLearner_ReturnedTableIsACopy verifies that neither side sees what the
// other changes, the slices included.
func TestOIDLearner_ReturnedTableIsACopy(t *testing.T) {
	for name, read := range learnedTableReaders {
		t.Run(name, func(t *testing.T) {
			learner := NewOIDLearner(nil)
			learner.LearnFromResponses(ifTableWalk)

			before := read(learner)
			learner.MergeWithMIBMetadata(newIfIndexCache())
			if before.Source != "learned" || len(before.IndexNames) != 0 {
				t.Errorf("the merge changed a table returned before it: %+v", before)
			}

			changed := read(learner)
			if !slices.Equal(changed.IndexNames, []string{"ifIndex"}) {
				t.Fatalf("IndexNames = %v after the merge, want [ifIndex]", changed.IndexNames)
			}
			changed.IndexNames[0] = "changed"
			changed.IndexTypes[0] = "changed"
			changed.ColumnOIDs[0] = "changed"

			after := read(learner)
			if after.IndexNames[0] != "ifIndex" || after.IndexTypes[0] != "Integer32" || after.ColumnOIDs[0] != ifEntryOID+".10" {
				t.Errorf("a change to a returned table reached the learner: %+v", after)
			}
		})
	}
}
