package mapping

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Load loads all mapping packs from the given directory.
func Load(fsys fs.FS, dir string) (*Set, error) {
	set := &Set{
		packs:   make(map[string]*Pack),
		entries: make(map[string]map[string]MetricEntry),
	}

	// Walk the directory and load all YAML files
	err := fs.WalkDir(fsys, dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if filepath.Ext(path) == ".yaml" || filepath.Ext(path) == ".yml" {
			pack, err := loadPack(fsys, path)
			if err != nil {
				return fmt.Errorf("loading pack %s: %w", path, err)
			}
			if err := set.addPack(pack); err != nil {
				return fmt.Errorf("adding pack %s: %w", path, err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return set, nil
}

// loadPack loads a single pack from a file.
func loadPack(fsys fs.FS, path string) (*Pack, error) {
	data, err := fs.ReadFile(fsys, path)
	if err != nil {
		return nil, err
	}

	var pack Pack
	if err := yaml.Unmarshal(data, &pack); err != nil {
		return nil, fmt.Errorf("unmarshaling YAML: %w", err)
	}

	// Validate the pack
	errs := pack.Validate()
	if len(errs) > 0 {
		// Combine all errors into one error message
		var errorMessages []string
		for _, err := range errs {
			errorMessages = append(errorMessages, err.Error())
		}
		return nil, fmt.Errorf("validation failed: %s", strings.Join(errorMessages, "; "))
	}

	return &pack, nil
}

// addPack adds a pack to the set, checking for conflicts.
func (s *Set) addPack(pack *Pack) error {
	// Check for conflicts across packs
	for _, existing := range s.packs {
		if existing.Metadata.Vendor == pack.Metadata.Vendor {
			// Check if any metric from this new pack conflicts with existing ones
			for _, newMetric := range pack.Metrics {
				if existingEntry, exists := s.entries[pack.Metadata.Vendor][newMetric.From]; exists {
					return fmt.Errorf("conflict: vendor %s already has mapping for %q (from %s)", pack.Metadata.Vendor, newMetric.From, existingEntry.Pack.Metadata.Name)
				}
			}
		}
	}

	// Add the pack
	s.packs[pack.Metadata.Name] = pack
	
	// Initialize vendor entries map if needed
	if s.entries[pack.Metadata.Vendor] == nil {
		s.entries[pack.Metadata.Vendor] = make(map[string]MetricEntry)
	}
	
	// Add metrics to lookup table
	for _, metric := range pack.Metrics {
		s.entries[pack.Metadata.Vendor][metric.From] = metric
		s.entries[pack.Metadata.Vendor][metric.From] = metric
	}

	return nil
}

// Lookup finds a mapping entry for the given vendor and name.
func (s *Set) Lookup(vendor, name string) (Entry, bool) {
	entries, exists := s.entries[vendor]
	if !exists {
		return Entry{}, false
	}
	
	entry, exists := entries[name]
	if !exists {
		return Entry{}, false
	}
	
	return Entry{
		Pack:        s.packs[entry.Pack.Metadata.Name],
		MetricEntry: entry,
	}, true
}

// Marshal converts a pack to its YAML representation.
func (p *Pack) Marshal() ([]byte, error) {
	// Sort metrics by from name for canonical output
	sortedMetrics := make([]MetricEntry, len(p.Metrics))
	copy(sortedMetrics, p.Metrics)
	sort.Slice(sortedMetrics, func(i, j int) bool {
		return sortedMetrics[i].From < sortedMetrics[j].From
	})
	
	// Set the sorted metrics back to the pack
	p.Metrics = sortedMetrics
	
	// Marshal with yaml
	return yaml.Marshal(p)
}