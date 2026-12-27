// Package selector decides which OIDs a device should be polled for, given its
// profile and the MIB metadata available.
package selector

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/jeremyhahn/go-netmon/internal/config"
	"github.com/jeremyhahn/go-netmon/internal/mib"
	"github.com/jeremyhahn/go-netmon/internal/mib/storage"
)

// DeviceProfile defines which OIDs to poll for a device type
type DeviceProfile struct {
	Name          string   `yaml:"name"`
	Description   string   `yaml:"description"`
	Modules       []string `yaml:"modules"`        // MIB modules to load (e.g., "IF-MIB", "SNMPv2-MIB")
	IncludeOIDs   []string `yaml:"include_oids"`   // OID patterns to include (regex)
	ExcludeOIDs   []string `yaml:"exclude_oids"`   // OID patterns to exclude (regex)
	IncludeNames  []string `yaml:"include_names"`  // OID names to include (regex)
	ExcludeNames  []string `yaml:"exclude_names"`  // OID names to exclude (regex)
	IncludeTables bool     `yaml:"include_tables"` // Whether to include table OIDs (default: false)
	MaxOIDs       int      `yaml:"max_oids"`       // Maximum number of OIDs to poll (0 = unlimited)
}

// Selector selects OIDs to poll based on device profiles and MIB metadata
type Selector struct {
	storage *storage.Storage
}

// New creates a new OID selector
func New(store *storage.Storage) *Selector {
	return &Selector{
		storage: store,
	}
}

// SelectOIDs selects OIDs to poll for a device based on its profile
func (s *Selector) SelectOIDs(profile *DeviceProfile) ([]*mib.OIDMetadata, error) {
	if profile == nil {
		return nil, fmt.Errorf("profile cannot be nil")
	}

	var allOIDs []*mib.OIDMetadata

	// Collect OIDs from all specified modules
	for _, moduleName := range profile.Modules {
		oids, err := s.storage.GetPollableOIDs(moduleName)
		if err != nil {
			// A module that is not loaded yields no objects and no error, so
			// this is a store that could not be read.
			return nil, fmt.Errorf("failed to get pollable OIDs of module %s: %w", moduleName, err)
		}
		allOIDs = append(allOIDs, oids...)
	}

	// If no modules specified, get all pollable OIDs
	if len(profile.Modules) == 0 {
		oids, err := s.storage.GetPollableOIDs("")
		if err != nil {
			return nil, fmt.Errorf("failed to get pollable OIDs: %w", err)
		}
		allOIDs = oids
	}

	// Apply filters
	filtered := s.applyFilters(allOIDs, profile)

	// Apply limit
	if profile.MaxOIDs > 0 && len(filtered) > profile.MaxOIDs {
		filtered = filtered[:profile.MaxOIDs]
	}

	return filtered, nil
}

// applyFilters applies include/exclude filters to OIDs
func (s *Selector) applyFilters(oids []*mib.OIDMetadata, profile *DeviceProfile) []*mib.OIDMetadata {
	var filtered []*mib.OIDMetadata

	filter := compileModuleFilter(config.ModuleFilter{
		IncludeOIDs:  profile.IncludeOIDs,
		ExcludeOIDs:  profile.ExcludeOIDs,
		IncludeNames: profile.IncludeNames,
		ExcludeNames: profile.ExcludeNames,
	})

	for _, oid := range oids {
		// Skip tables if not included
		if !profile.IncludeTables && (oid.IsTable || oid.IsTableEntry) {
			continue
		}

		if _, ok := filter.allows(oid); !ok {
			continue
		}

		filtered = append(filtered, oid)
	}

	return filtered
}

// compilePatterns compiles a list of regex patterns
func compilePatterns(patterns []string) []*regexp.Regexp {
	var compiled []*regexp.Regexp
	for _, pattern := range patterns {
		if re, err := regexp.Compile(pattern); err == nil {
			compiled = append(compiled, re)
		}
	}
	return compiled
}

// matchesAny checks if a string matches any of the regex patterns
func matchesAny(s string, patterns []*regexp.Regexp) bool {
	for _, pattern := range patterns {
		if pattern.MatchString(s) {
			return true
		}
	}
	return false
}

// GetStatistics returns statistics about selected OIDs
func (s *Selector) GetStatistics(profile *DeviceProfile) (*SelectionStats, error) {
	oids, err := s.SelectOIDs(profile)
	if err != nil {
		return nil, err
	}

	stats := &SelectionStats{
		TotalOIDs: len(oids),
		ByModule:  make(map[string]int),
		ByType:    make(map[string]int),
	}

	for _, oid := range oids {
		stats.ByModule[oid.Module]++
		stats.ByType[oid.Type]++

		switch {
		case oid.IsCounter():
			stats.Counters++
		case oid.IsGauge():
			stats.Gauges++
		case oid.IsString():
			stats.Strings++
		}
	}

	return stats, nil
}

// SelectionStats holds statistics about OID selection
type SelectionStats struct {
	TotalOIDs int
	Counters  int
	Gauges    int
	Strings   int
	ByModule  map[string]int
	ByType    map[string]int
}

// String returns a human-readable representation of statistics
func (s *SelectionStats) String() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Total OIDs: %d\n", s.TotalOIDs)
	fmt.Fprintf(&sb, "  Counters: %d\n", s.Counters)
	fmt.Fprintf(&sb, "  Gauges: %d\n", s.Gauges)
	fmt.Fprintf(&sb, "  Strings: %d\n", s.Strings)
	fmt.Fprintf(&sb, "By Module:\n")
	for module, count := range s.ByModule {
		fmt.Fprintf(&sb, "  %s: %d\n", module, count)
	}
	return sb.String()
}
