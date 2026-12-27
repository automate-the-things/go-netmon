package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/semaphore"
)

// errNotFound marks a file the server answered 404 for.
var errNotFound = errors.New("file not on the server")

// Downloader handles MIB file downloads from GitHub
type Downloader struct {
	client  *http.Client
	baseURL string
}

// NewDownloader creates a new MIB downloader
func NewDownloader(baseURL string, timeout time.Duration) *Downloader {
	return &Downloader{
		client: &http.Client{
			Timeout: timeout,
		},
		baseURL: baseURL,
	}
}

// DownloadAll downloads multiple MIBs concurrently with progress tracking.
//
// It refuses a MaxConcurrency below 1. When ctx ends early it starts no further
// download, waits for those in flight, and returns the statistics of what was
// attempted along with the error.
func (d *Downloader) DownloadAll(ctx context.Context, mibs []string, opts *DownloadOptions) (*Statistics, error) {
	if opts == nil {
		opts = DefaultDownloadOptions()
	}

	if opts.MaxConcurrency < 1 {
		return nil, fmt.Errorf("maximum concurrency must be at least 1, got %d", opts.MaxConcurrency)
	}

	// Ensure output directory exists
	if err := os.MkdirAll(opts.OutputDir, 0o755); err != nil {
		return nil, fmt.Errorf("failed to create output directory: %w", err)
	}

	start := time.Now()
	stats := &Statistics{
		TotalMIBs:    len(mibs),
		FailedMIBs:   make([]string, 0),
		NotFoundMIBs: make([]string, 0),
	}

	// Use semaphore to limit concurrency
	sem := semaphore.NewWeighted(int64(opts.MaxConcurrency))
	var wg sync.WaitGroup

	var counts progressCounts

	// listsMu guards stats.FailedMIBs and stats.NotFoundMIBs.
	var listsMu sync.Mutex

	stopProgress := func() {}
	if opts.ProgressUpdates {
		stopProgress = counts.report(len(mibs))
	}

	// Download MIBs concurrently
	var acquireErr error
	for _, mib := range mibs {
		if err := sem.Acquire(ctx, 1); err != nil {
			acquireErr = fmt.Errorf("failed to acquire semaphore: %w", err)
			break
		}

		wg.Add(1)
		go func(mibName string) {
			defer wg.Done()
			defer sem.Release(1)

			outputPath := filepath.Join(opts.OutputDir, mibName+".my")

			// Check if file already exists
			if !opts.Overwrite {
				if _, err := os.Stat(outputPath); err == nil {
					counts.alreadyExists.Add(1)
					return
				}
			}

			// Try to download the MIB
			err := d.downloadMIB(ctx, mibName, outputPath)
			if err != nil {
				if errors.Is(err, errNotFound) {
					counts.notFound.Add(1)
					listsMu.Lock()
					stats.NotFoundMIBs = append(stats.NotFoundMIBs, mibName)
					listsMu.Unlock()
				} else {
					counts.failed.Add(1)
					listsMu.Lock()
					stats.FailedMIBs = append(stats.FailedMIBs, fmt.Sprintf("%s: %v", mibName, err))
					listsMu.Unlock()
				}
				return
			}

			counts.downloaded.Add(1)
		}(mib)
	}

	wg.Wait()
	stopProgress()

	// Final progress update
	if opts.ProgressUpdates {
		fmt.Println() // New line after progress
	}

	// Update final statistics
	stats.Downloaded = int(counts.downloaded.Load())
	stats.AlreadyExists = int(counts.alreadyExists.Load())
	stats.NotFound = int(counts.notFound.Load())
	stats.Failed = int(counts.failed.Load())
	stats.Duration = time.Since(start)

	return stats, acquireErr
}

// progressCounts counts the finished downloads by outcome.
type progressCounts struct {
	downloaded, alreadyExists, notFound, failed atomic.Int32
}

// report prints the progress towards total every second until every download
// has finished or the returned stop is called. stop waits for the printing to end.
func (c *progressCounts) report(total int) (stop func()) {
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)

	go func() {
		defer wg.Done()

		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-done:
				return
			case <-ticker.C:
			}

			d, a := int(c.downloaded.Load()), int(c.alreadyExists.Load())
			n, f := int(c.notFound.Load()), int(c.failed.Load())
			completed := d + a + n + f
			if completed >= total {
				return
			}

			fmt.Printf("\rProgress: %d/%d (Downloaded: %d, Exists: %d, Not Found: %d, Failed: %d)",
				completed, total, d, a, n, f)
		}
	}()

	return func() {
		close(done)
		wg.Wait()
	}
}

// downloadMIB downloads a single MIB file
func (d *Downloader) downloadMIB(ctx context.Context, mibName, outputPath string) error {
	// Try common MIB filename patterns
	filenames := []string{
		mibName + ".my", // Standard format (e.g., CISCO-SYSTEM-MIB.my)
	}

	// If it doesn't already end with -MIB, try adding it
	if !strings.HasSuffix(mibName, "-MIB") {
		filenames = append(filenames, mibName+"-MIB.my")
	}

	// If it ends with -MIB, also try without it
	if strings.HasSuffix(mibName, "-MIB") {
		baseName := strings.TrimSuffix(mibName, "-MIB")
		filenames = append(filenames, baseName+".my")
	}

	var lastErr error
	for _, filename := range filenames {
		url := d.baseURL + "/" + filename

		err := d.downloadFile(ctx, url, outputPath)
		if err == nil {
			return nil
		}

		lastErr = err
		if !errors.Is(err, errNotFound) {
			// If it's not a 404, don't try other patterns
			break
		}
	}

	return lastErr
}

// downloadFile downloads a file from a URL to a local path
func (d *Downloader) downloadFile(ctx context.Context, url, outputPath string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := d.client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to download: %w", err)
	}
	// Closing the body only returns the connection to the pool; the call's
	// outcome is already determined by what was read above.
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("HTTP %s: %w", resp.Status, errNotFound)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, resp.Status)
	}

	// Create temporary file first
	tmpPath := outputPath + ".tmp"
	out, err := os.Create(tmpPath) // #nosec G304 -- tmpPath is derived from the caller's configured output directory
	if err != nil {
		return fmt.Errorf("failed to create file: %w", err)
	}
	defer func() {
		// The success path closes out explicitly below and checks that error;
		// this close only covers the early returns, and the removal of a
		// half-written temp file is best effort by definition.
		_ = out.Close()
		if err != nil {
			_ = os.Remove(tmpPath)
		}
	}()

	// Copy content
	if _, err = io.Copy(out, resp.Body); err != nil {
		return fmt.Errorf("failed to write file: %w", err)
	}

	// Close before rename
	if err = out.Close(); err != nil {
		return fmt.Errorf("failed to close file: %w", err)
	}

	// Rename temp file to final name
	if err = os.Rename(tmpPath, outputPath); err != nil {
		return fmt.Errorf("failed to rename file: %w", err)
	}

	return nil
}
