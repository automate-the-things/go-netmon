package api

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// The catalog is read once and kept, not fetched on every click.
//
// Every dashboard load re-read it whole: four Prometheus queries returning
// 12,324 catalog rows and 13,534 enumeration rows, decoded from JSON, on every
// request. Measured on monitor-01 before this existed, opening one device took 4 to 6
// seconds and most of that was re-downloading a description of the fleet's
// metrics that had not changed since the last time anyone clicked.
//
// It is cacheable because of what it is: the catalog describes what the loaded
// MIBs mean, and that changes when a MIB is imported or reloaded -- an
// operator action, minutes or days apart -- not when a device is polled. The
// readings on the dashboard are live and are not cached; only the words on the
// panels are.

// CatalogRefreshInterval is how often the held catalog is re-read in the
// background.
//
// It is not a staleness bound so much as a backstop: an import refreshes the
// catalog immediately through Refresh, so this only catches a change made by
// something other than this process -- another collector's MIB reload, or a
// direct edit to the poller's store. Five minutes is well inside the hour-long
// window a consumer reads with, so nothing can age out while a refresh is
// pending.
const CatalogRefreshInterval = 5 * time.Minute

// catalogCache holds the metric catalog; readers wait on Prometheus only until a first read succeeds.
type catalogCache struct {
	// read is what fills the cache. Injected so the cache can be tested
	// without a Prometheus.
	read func(context.Context) metricCatalogResult

	mu     sync.Mutex
	held   metricCatalogResult
	primed bool

	// reading is the read in progress, or nil. There is at most one, and a
	// load that finds the cache cold takes its answer, failed or not: a burst
	// makes one request to Prometheus, and no load waits for a second one.
	reading *catalogReading
}

// catalogReading is one read of the catalog. The result is set before done is closed.
type catalogReading struct {
	done   chan struct{}
	result metricCatalogResult
}

func newCatalogCache(read func(context.Context) metricCatalogResult) *catalogCache {
	return &catalogCache{read: read}
}

// Catalog returns the held catalog, filling it first if it has never been read.
//
// The synchronous fill is deliberate and stops at the first read that succeeds: a
// dashboard opened in the seconds after a restart should wait and get labeled
// panels, not render unlabeled ones and leave the operator wondering why the
// units are missing.
func (c *catalogCache) Catalog(ctx context.Context) metricCatalogResult {
	c.mu.Lock()
	if c.primed {
		defer c.mu.Unlock()
		return c.held
	}
	if reading := c.reading; reading != nil {
		c.mu.Unlock()
		select {
		case <-reading.done:
			return reading.result
		case <-ctx.Done():
			return metricCatalogResult{}
		}
	}
	reading := c.begin()
	c.mu.Unlock()

	// Other loads may be waiting for this read, so it outlives this caller's
	// request. The Prometheus client's own timeout bounds it.
	return c.fill(context.WithoutCancel(ctx), reading)
}

// Refresh re-reads the catalog and replaces what is held.
//
// Called on a timer and whenever a MIB import changes what the catalog can
// describe. A read that fails leaves the previous catalog in place rather than
// blanking it: the descriptions it holds are still the best available answer,
// and replacing them with nothing would strip every panel of its units and
// enumerations because Prometheus was briefly unwell.
//
// It waits for a read already in progress and then makes its own: the earlier
// one may have started before the change that asked for this refresh.
func (c *catalogCache) Refresh(ctx context.Context) {
	c.mu.Lock()
	for c.reading != nil {
		done := c.reading.done
		c.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			return
		}
		c.mu.Lock()
	}
	reading := c.begin()
	c.mu.Unlock()

	c.fill(ctx, reading)
}

// begin records a new read as the one in progress. The caller holds c.mu.
func (c *catalogCache) begin() *catalogReading {
	c.reading = &catalogReading{done: make(chan struct{})}
	return c.reading
}

// fill makes the read, stores the catalog when it is readable, and gives the
// answer to every load waiting on it.
func (c *catalogCache) fill(ctx context.Context, reading *catalogReading) metricCatalogResult {
	// Deferred so that a read that panics does not leave the waiters blocked.
	defer func() {
		c.mu.Lock()
		c.reading = nil
		c.mu.Unlock()
		close(reading.done)
	}()

	fresh := c.read(ctx)

	c.mu.Lock()
	defer c.mu.Unlock()

	switch {
	case fresh.readable:
		c.held = fresh
		c.primed = true
	case c.primed:
		// An unreadable catalog is not an empty one: keep what is held.
		slog.WarnContext(ctx, "Failed to re-read the metric catalog; keeping the previous one", "entries", len(c.held.entries))
		fresh = c.held
	}
	// A failed first read is not held: the next load must ask again.

	reading.result = fresh
	return fresh
}

// Run refreshes the catalog until ctx is done.
func (c *catalogCache) Run(ctx context.Context) {
	ticker := time.NewTicker(CatalogRefreshInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.Refresh(ctx)
		}
	}
}
