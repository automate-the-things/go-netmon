package api

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// The catalog is cached between reads.

// countingRead is a catalog read that records how often it was asked.
type countingRead struct {
	calls  atomic.Int64
	result metricCatalogResult
}

func (c *countingRead) read(context.Context) metricCatalogResult {
	c.calls.Add(1)
	return c.result
}

func describing(metrics ...string) metricCatalogResult {
	entries := make(map[string]CatalogEntry, len(metrics))
	for _, m := range metrics {
		entries[m] = CatalogEntry{Metric: m, Unit: "octets"}
	}
	return metricCatalogResult{entries: entries, readable: true}
}

// TestTheCatalogIsReadOnceNotOncePerDashboard is the whole point.
func TestTheCatalogIsReadOnceNotOncePerDashboard(t *testing.T) {
	source := &countingRead{result: describing("snmp_ifInOctets")}
	cache := newCatalogCache(source.read)

	for i := 0; i < 10; i++ {
		held := cache.Catalog(context.Background())
		if len(held.entries) != 1 {
			t.Fatalf("read %d returned %d entries, want 1", i, len(held.entries))
		}
	}

	if got := source.calls.Load(); got != 1 {
		t.Errorf("Prometheus was asked %d times for ten dashboard loads, want 1", got)
	}
}

// TestABurstOnAColdCacheMakesOneRequest covers the thundering herd.
//
// A restart followed by several browsers opening dashboards at once would
// otherwise send one full catalog read per browser, at the moment Prometheus is
// least able to serve them.
func TestABurstOnAColdCacheMakesOneRequest(t *testing.T) {
	source := &countingRead{result: describing("snmp_ifInOctets")}
	cache := newCatalogCache(source.read)

	var wait sync.WaitGroup
	for i := 0; i < 20; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			cache.Catalog(context.Background())
		}()
	}
	wait.Wait()

	if got := source.calls.Load(); got != 1 {
		t.Errorf("twenty simultaneous loads made %d requests, want 1", got)
	}
}

// TestRefreshReplacesWhatIsHeld is what a MIB import triggers.
func TestRefreshReplacesWhatIsHeld(t *testing.T) {
	source := &countingRead{result: describing("snmp_ifInOctets")}
	cache := newCatalogCache(source.read)
	cache.Catalog(context.Background())

	source.result = describing("snmp_ifInOctets", "snmp_newlyImported")
	cache.Refresh(context.Background())

	held := cache.Catalog(context.Background())
	if _, described := held.entries["snmp_newlyImported"]; !described {
		t.Error("a refresh did not pick up the module that was just imported")
	}
}

// TestAFailedRefreshKeepsTheDescriptionsItHas checks a failed refresh keeps the cached catalog.
func TestAFailedRefreshKeepsTheDescriptionsItHas(t *testing.T) {
	source := &countingRead{result: describing("snmp_ifInOctets")}
	cache := newCatalogCache(source.read)
	cache.Catalog(context.Background())

	source.result = metricCatalogResult{entries: map[string]CatalogEntry{}, readable: false}
	cache.Refresh(context.Background())

	held := cache.Catalog(context.Background())
	if len(held.entries) != 1 {
		t.Errorf("entries = %d, want the 1 it already had: a failed re-read must "+
			"not blank every panel's labels", len(held.entries))
	}
	if !held.readable {
		t.Error("the held catalog is reported unreadable; it was read successfully " +
			"and is being served")
	}
}

// TestAnUnreadableCatalogOnAColdCacheIsReportedAsSuch keeps the failed-read
// signal intact when there is nothing to fall back on.
func TestAnUnreadableCatalogOnAColdCacheIsReportedAsSuch(t *testing.T) {
	source := &countingRead{
		result: metricCatalogResult{entries: map[string]CatalogEntry{}, readable: false},
	}
	cache := newCatalogCache(source.read)

	held := cache.Catalog(context.Background())
	if held.readable {
		t.Error("a cold cache whose first read failed reported a readable catalog; " +
			"every panel would be filed as unattributed with no explanation")
	}
}

// TestAFailedFirstReadIsNotHeld checks that the next load after a failed first
// read asks again, and that the good answer is then kept.
func TestAFailedFirstReadIsNotHeld(t *testing.T) {
	answers := []metricCatalogResult{
		{entries: map[string]CatalogEntry{}, readable: false},
		describing("snmp_ifInOctets"),
	}
	calls := 0
	cache := newCatalogCache(func(context.Context) metricCatalogResult {
		answer := answers[min(calls, len(answers)-1)]
		calls++
		return answer
	})

	if first := cache.Catalog(context.Background()); first.readable {
		t.Fatal("the failed first read was reported readable")
	}

	for i := 0; i < 2; i++ {
		held := cache.Catalog(context.Background())
		if !held.readable || len(held.entries) != 1 {
			t.Fatalf("load %d after the failed read: readable = %v, entries = %d, want true and 1",
				i, held.readable, len(held.entries))
		}
	}
	if calls != 2 {
		t.Errorf("Prometheus was asked %d times, want 2", calls)
	}
}

// stalledRead is a catalog read that answers only after stall.
func stalledRead(source *countingRead, stall time.Duration) func(context.Context) metricCatalogResult {
	return func(ctx context.Context) metricCatalogResult {
		answer := source.read(ctx)
		select {
		case <-time.After(stall):
			return answer
		case <-ctx.Done():
			return metricCatalogResult{entries: map[string]CatalogEntry{}}
		}
	}
}

// TestLoadsWaitingOnAFailedFirstReadShareTheFailure checks that a stalled
// Prometheus holds each waiting load for one read, and that a later load asks again.
func TestLoadsWaitingOnAFailedFirstReadShareTheFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const stall = 10 * time.Second
		source := &countingRead{result: metricCatalogResult{entries: map[string]CatalogEntry{}}}
		cache := newCatalogCache(stalledRead(source, stall))

		var wait sync.WaitGroup
		for range 5 {
			wait.Go(func() {
				start := time.Now()
				if cache.Catalog(t.Context()).readable {
					t.Error("a load that shared a failed read was given a readable catalog")
				}
				if waited := time.Since(start); waited != stall {
					t.Errorf("a load waited %v, want the %v of one read", waited, stall)
				}
			})
		}
		wait.Wait()
		if got := source.calls.Load(); got != 1 {
			t.Errorf("five simultaneous loads made %d reads, want 1", got)
		}

		source.result = describing("snmp_ifInOctets")
		if held := cache.Catalog(t.Context()); !held.readable || len(held.entries) != 1 {
			t.Errorf("the next load: readable = %v, entries = %d, want true and 1",
				held.readable, len(held.entries))
		}
		if got := source.calls.Load(); got != 2 {
			t.Errorf("the next load brought the reads to %d, want 2", got)
		}
	})
}

// TestALoadThatGoesAwayDoesNotFailTheOthers checks that the load that started
// the read can be canceled without failing the loads that share it.
func TestALoadThatGoesAwayDoesNotFailTheOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := &countingRead{result: describing("snmp_ifInOctets")}
		cache := newCatalogCache(stalledRead(source, 10*time.Second))

		leaving, leave := context.WithCancel(t.Context())
		start := time.Now()
		var wait sync.WaitGroup
		wait.Go(func() {
			if left := cache.Catalog(leaving); left.readable || left.entries == nil {
				t.Errorf("the canceled load: readable = %v, entries = %v, want false and an empty map",
					left.readable, left.entries)
			}
			if waited := time.Since(start); waited != time.Second {
				t.Errorf("the canceled load returned after %v, want 1s", waited)
			}
		})
		synctest.Wait()
		wait.Go(func() {
			if !cache.Catalog(t.Context()).readable {
				t.Error("a load failed because the one that started the read was canceled")
			}
		})
		time.Sleep(time.Second)
		leave()
		wait.Wait()

		if got := source.calls.Load(); got != 1 {
			t.Errorf("Prometheus was asked %d times, want 1", got)
		}
	})
}

// TestARefreshReadsAgainAfterTheReadInProgress checks that a refresh does not
// take the answer of a read that began before it.
func TestARefreshReadsAgainAfterTheReadInProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := &countingRead{result: describing("snmp_ifInOctets")}
		cache := newCatalogCache(stalledRead(source, 10*time.Second))

		var wait sync.WaitGroup
		wait.Go(func() { cache.Catalog(t.Context()) })
		synctest.Wait()

		source.result = describing("snmp_ifInOctets", "snmp_newlyImported")
		cache.Refresh(t.Context())
		wait.Wait()

		if _, described := cache.Catalog(t.Context()).entries["snmp_newlyImported"]; !described {
			t.Error("the refresh kept the answer of a read that began before the import")
		}
	})
}
