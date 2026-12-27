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

// stalledRead is how long a Prometheus that does not answer holds a read: the
// timeout of the Prometheus client.
const stalledRead = 10 * time.Second

// stallingOnce fails its first read after stalledRead, and then answers at once.
func stallingOnce(calls *atomic.Int64) func(context.Context) metricCatalogResult {
	return func(ctx context.Context) metricCatalogResult {
		if calls.Add(1) > 1 {
			return describing("snmp_ifInOctets")
		}
		select {
		case <-time.After(stalledRead):
		case <-ctx.Done():
		}
		return metricCatalogResult{entries: map[string]CatalogEntry{}, readable: false}
	}
}

// TestLoadsWaitingOnAFailedFirstReadShareItsResult checks that loads that reach
// a cold cache together all answer when the one read fails, inside the server's
// write deadline, and that the next load reads again.
func TestLoadsWaitingOnAFailedFirstReadShareItsResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int64
		cache := newCatalogCache(stallingOnce(&calls))

		start := time.Now()
		var wait sync.WaitGroup
		for range 5 {
			wait.Go(func() {
				if cache.Catalog(t.Context()).readable {
					t.Error("a load that waited on the failed read was told the catalog is readable")
				}
				if elapsed := time.Since(start); elapsed >= ServerWriteTimeout {
					t.Errorf("a load took %v, past ServerWriteTimeout (%v)", elapsed, ServerWriteTimeout)
				}
			})
		}
		wait.Wait()

		if got := calls.Load(); got != 1 {
			t.Errorf("five loads waiting on one failed read made %d reads, want 1", got)
		}

		if next := cache.Catalog(t.Context()); !next.readable || len(next.entries) != 1 {
			t.Errorf("the next load: readable = %v, entries = %d, want true and 1",
				next.readable, len(next.entries))
		}
		if got := calls.Load(); got != 2 {
			t.Errorf("Prometheus was asked %d times after the next load, want 2", got)
		}
	})
}

// TestAClosedRequestDoesNotFailTheLoadsWaitingOnItsRead checks that the read is
// not canceled with the request that started it.
func TestAClosedRequestDoesNotFailTheLoadsWaitingOnItsRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := newCatalogCache(func(ctx context.Context) metricCatalogResult {
			select {
			case <-time.After(time.Second):
				return describing("snmp_ifInOctets")
			case <-ctx.Done():
				return metricCatalogResult{}
			}
		})

		first, closeFirst := context.WithCancel(t.Context())
		defer closeFirst()
		var wait sync.WaitGroup
		wait.Go(func() { cache.Catalog(first) })
		synctest.Wait()
		wait.Go(func() {
			if !cache.Catalog(t.Context()).readable {
				t.Error("a load failed because another request was closed")
			}
		})
		synctest.Wait()
		closeFirst()
		wait.Wait()
	})
}

// TestAClosedRequestStopsWaiting checks that a load waiting on another's read
// returns when its own request ends.
func TestAClosedRequestStopsWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int64
		cache := newCatalogCache(stallingOnce(&calls))

		var wait sync.WaitGroup
		wait.Go(func() { cache.Catalog(t.Context()) })
		synctest.Wait()

		start := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if cache.Catalog(ctx).readable {
			t.Error("a load whose request ended was told the catalog is readable")
		}
		if elapsed := time.Since(start); elapsed != time.Second {
			t.Errorf("the load returned after %v, want 1s", elapsed)
		}
		wait.Wait()
	})
}

// TestARefreshDuringAReadMakesItsOwn checks that a refresh does not take the
// answer of a read that began before it was asked for.
func TestARefreshDuringAReadMakesItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int64
		cache := newCatalogCache(stallingOnce(&calls))

		var wait sync.WaitGroup
		wait.Go(func() { cache.Catalog(t.Context()) })
		synctest.Wait()

		canceled, cancel := context.WithCancel(t.Context())
		cancel()
		cache.Refresh(canceled)
		if got := calls.Load(); got != 1 {
			t.Errorf("a canceled refresh made a read: %d reads, want 1", got)
		}

		cache.Refresh(t.Context())
		wait.Wait()
		if got := calls.Load(); got != 2 {
			t.Errorf("%d reads after the refresh, want 2", got)
		}
		if !cache.Catalog(t.Context()).readable {
			t.Error("the catalog the refresh read is not held")
		}
	})
}
