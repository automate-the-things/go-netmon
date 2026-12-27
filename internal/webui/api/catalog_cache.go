package api

import (
	"context"
	"log"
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

	// running is the read in progress, or nil. There is one at a time, and a
	// burst of dashboard loads against a cold cache shares its answer.
	running *catalogAttempt
}

// catalogAttempt is one read of the catalog. result is set before done is closed.
type catalogAttempt struct {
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
//
// Callers that arrive during a read share its answer, a failure included: each
// waits for one read at most, and only a later call reads again.
func (c *catalogCache) Catalog(ctx context.Context) metricCatalogResult {
	c.mu.Lock()
	if c.primed {
		held := c.held
		c.mu.Unlock()
		return held
	}
	attempt := c.running
	if attempt == nil {
		// Other callers may share this read, so it outlives the request that
		// started it. The Prometheus client's own timeout bounds it.
		attempt = c.start(context.WithoutCancel(ctx))
	}
	c.mu.Unlock()

	select {
	case <-attempt.done:
		return attempt.result
	case <-ctx.Done():
		return metricCatalogResult{entries: map[string]CatalogEntry{}}
	}
}

// Refresh re-reads the catalog and replaces what is held.
//
// Called on a timer and whenever a MIB import changes what the catalog can
// describe. A read that fails leaves the previous catalog in place rather than
// blanking it: the descriptions it holds are still the best available answer,
// and replacing them with nothing would strip every panel of its units and
// enumerations because Prometheus was briefly unwell.
//
// It never shares a read already in progress, which may predate the change that
// asked for this one.
func (c *catalogCache) Refresh(ctx context.Context) {
	c.mu.Lock()
	for c.running != nil {
		earlier := c.running
		c.mu.Unlock()
		<-earlier.done
		c.mu.Lock()
	}
	attempt := c.start(ctx)
	c.mu.Unlock()

	<-attempt.done
}

// start begins a read of the catalog. The caller holds c.mu, and c.running is nil.
func (c *catalogCache) start(ctx context.Context) *catalogAttempt {
	attempt := &catalogAttempt{done: make(chan struct{})}
	c.running = attempt

	go func() {
		fresh := c.read(ctx)

		c.mu.Lock()
		defer c.mu.Unlock()
		attempt.result = c.keep(fresh)
		c.running = nil
		close(attempt.done)
	}()
	return attempt
}

// keep stores a readable catalog and returns the one to serve. The caller holds c.mu.
func (c *catalogCache) keep(fresh metricCatalogResult) metricCatalogResult {
	// An unreadable catalog is not an empty one: keep what is held.
	if !fresh.readable && c.primed {
		log.Printf("WARNING: the metric catalog could not be re-read; keeping %d entries",
			len(c.held.entries))
		return c.held
	}

	// Nor is it a first fill: the next load must ask again.
	if !fresh.readable {
		return fresh
	}

	c.held = fresh
	c.primed = true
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
