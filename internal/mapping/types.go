package mapping

import (
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Pack represents a mapping pack.
type Pack struct {
	APIVersion string    `yaml:"apiVersion"`
	Kind       string    `yaml:"kind"`
	Metadata   Metadata  `yaml:"metadata"`
	Attributes []AttributeRename `yaml:"attributes,omitempty"`
	Metrics    []MetricEntry `yaml:"metrics"`
}

// Metadata contains metadata about the pack.
type Metadata struct {
	Name        string      `yaml:"name"`
	Vendor      string      `yaml:"vendor"`
	Description string      `yaml:"description"`
	Sources     []Source    `yaml:"sources"`
}

// Source describes a source of information for the mapping.
type Source struct {
	ID    string `yaml:"id"`
	Title string `yaml:"title"`
	URL   string `yaml:"url"`
}

// AttributeRename represents a tag → attribute rename.
type AttributeRename struct {
	From string `yaml:"from"`
	To   string `yaml:"to"`
}

// MetricEntry represents one metric mapping.
type MetricEntry struct {
	From      string            `yaml:"from"`
	FromType  string            `yaml:"from_type"`
	To        string            `yaml:"to"`
	ToType    string            `yaml:"to_type"`
	Monotonic bool              `yaml:"monotonic,omitempty"`
	Unit      string            `yaml:"unit"`
	Scale     float64           `yaml:"scale,omitempty"`
	Where     map[string]string `yaml:"where,omitempty"`
	Attributes []AttributeRename `yaml:"attributes,omitempty"`
	Source    string            `yaml:"source"`
	Note      string            `yaml:"note,omitempty"`
}

// Set holds a collection of mapping packs.
type Set struct {
	packs   map[string]*Pack
	entries map[string]map[string]MetricEntry // vendor -> from name -> entry
}

// Entry represents a lookup result for a metric.
type Entry struct {
	Pack *Pack
	MetricEntry
}

// Validate checks the pack structure and returns all validation problems.
func (p *Pack) Validate() []error {
	var errs []error

	// Check apiVersion and kind
	if p.APIVersion != "opsmk.dev/mapping/v1alpha1" {
		errs = append(errs, fmt.Errorf("apiVersion must be 'opsmk.dev/mapping/v1alpha1', got %q", p.APIVersion))
	}
	if p.Kind != "MappingPack" {
		errs = append(errs, fmt.Errorf("kind must be 'MappingPack', got %q", p.Kind))
	}

	// Check metadata
	if p.Metadata.Name == "" {
		errs = append(errs, fmt.Errorf("metadata.name is required"))
	}
	if p.Metadata.Vendor == "" {
		errs = append(errs, fmt.Errorf("metadata.vendor is required"))
	}
	if p.Metadata.Vendor != "datadog" {
		errs = append(errs, fmt.Errorf("vendor must be 'datadog', got %q", p.Metadata.Vendor))
	}

	// Check sources
	sourceMap := make(map[string]bool)
	for _, source := range p.Metadata.Sources {
		if source.ID == "" {
			errs = append(errs, fmt.Errorf("source ID is required"))
		}
		if source.URL == "" {
			errs = append(errs, fmt.Errorf("source URL is required for source %q", source.ID))
		}
		if sourceMap[source.ID] {
			errs = append(errs, fmt.Errorf("duplicate source ID %q", source.ID))
		}
		sourceMap[source.ID] = true
	}

	// Check metrics
	fromMap := make(map[string]bool)
	for _, metric := range p.Metrics {
		// Check from uniqueness within pack
		if fromMap[metric.From] {
			errs = append(errs, fmt.Errorf("duplicate from name %q in pack", metric.From))
		}
		fromMap[metric.From] = true

		// Validate from type
		if !isValidType(metric.FromType) {
			errs = append(errs, fmt.Errorf("invalid from_type %q for metric %q", metric.FromType, metric.From))
		}

		// Validate to type
		if !isValidType(metric.ToType) {
			errs = append(errs, fmt.Errorf("invalid to_type %q for metric %q", metric.ToType, metric.From))
		}

		// Validate unit
		if metric.Unit == "" {
			errs = append(errs, fmt.Errorf("unit is required for metric %q", metric.From))
		}

		// Check scale
		if metric.Scale <= 0 {
			errs = append(errs, fmt.Errorf("scale must be greater than 0 for metric %q", metric.From))
		}

		// Check monotonic
		if metric.Monotonic && metric.ToType != "sum" {
			errs = append(errs, fmt.Errorf("monotonic is only allowed for sum type, got %q for metric %q", metric.ToType, metric.From))
		}

		// Validate attribute names
		if !isValidOtelName(metric.To) {
			errs = append(errs, fmt.Errorf("invalid OTel name %q for metric %q", metric.To, metric.From))
		}

		// Check source references
		if metric.Source != "" {
			if _, exists := sourceMap[metric.Source]; !exists {
				errs = append(errs, fmt.Errorf("source %q not found in metadata.sources for metric %q", metric.Source, metric.From))
			}
		}

		// Validate attributes
		for _, attr := range metric.Attributes {
			if !isValidOtelName(attr.From) {
				errs = append(errs, fmt.Errorf("invalid from attribute name %q for metric %q", attr.From, metric.From))
			}
			if !isValidOtelName(attr.To) {
				errs = append(errs, fmt.Errorf("invalid to attribute name %q for metric %q", attr.To, metric.From))
			}
		}

		// Validate where clause
		for k, v := range metric.Where {
			if !isValidOtelName(k) {
				errs = append(errs, fmt.Errorf("invalid where key %q for metric %q", k, metric.From))
			}
			if !isValidOtelName(v) {
				errs = append(errs, fmt.Errorf("invalid where value %q for metric %q", v, metric.From))
			}
		}
	}

	return errs
}

// isValidType checks if a type is valid (gauge, count, rate, distribution).
func isValidType(t string) bool {
	validTypes := map[string]bool{
		"gauge":        true,
		"count":        true,
		"rate":         true,
		"distribution": true,
	}
	return validTypes[t]
}

// isValidOtelName checks if a name follows OTel naming rules.
func isValidOtelName(name string) bool {
	if name == "" {
		return false
	}
	
	// Must start with a letter
	if !isLetter(name[0]) {
		return false
	}
	
	// Can only contain lowercase letters, digits, dots and underscores
	re := regexp.MustCompile(`^[a-z0-9._]+$`)
	return re.MatchString(name)
}

func isLetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}