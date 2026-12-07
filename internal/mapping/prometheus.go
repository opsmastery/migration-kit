package mapping

import (
	"fmt"
	"github.com/prometheus/otlptranslator"
)

// Strategy defines how to translate OTel names to Prometheus names.
type Strategy string

const (
	// UnderscoreEscapingWithSuffixes uses underscore escaping with suffixes
	UnderscoreEscapingWithSuffixes Strategy = "underscore_escaping_with_suffixes"
	
	// NoTranslation uses no translation - just the original name
	NoTranslation Strategy = "no_translation"
)

// PrometheusName converts an entry's OTel name, unit and type into a Prometheus name.
func (e Entry) PrometheusName(strategy Strategy) (string, error) {
	// Use otlptranslator to get the name based on strategy
	var translator *otlptranslator.PrometheusNameTranslator
	
	switch strategy {
	case UnderscoreEscapingWithSuffixes:
		translator = otlptranslator.NewPrometheusNameTranslator(otlptranslator.WithUnderscoreEscapingWithSuffixes())
	case NoTranslation:
		translator = otlptranslator.NewPrometheusNameTranslator(otlptranslator.WithNoTranslation())
	default:
		return "", fmt.Errorf("unknown strategy %q", strategy)
	}
	
	// The translator needs to know the type and unit for proper naming
	promName, err := translator.Translate(e.To, e.Unit, e.ToType)
	if err != nil {
		return "", fmt.Errorf("translating to Prometheus name: %w", err)
	}
	
	return promName, nil
}

// Namer returns a NameMapper that can be used by the PromQL writer.
func (s *Set) Namer(vendor string, strategy Strategy) interface {
	MapMetric(name string) (string, bool)
} {
	return &nameMapper{
		set:      s,
		vendor:   vendor,
		strategy: strategy,
	}
}

// nameMapper implements the NameMapper interface for use with prometheus writer.
type nameMapper struct {
	set      *Set
	vendor   string
	strategy Strategy
}

// MapMetric implements NameMapper.
func (nm *nameMapper) MapMetric(name string) (string, bool) {
	entry, found := nm.set.Lookup(nm.vendor, name)
	if !found {
		// Return the sanitised name with mapped=false to indicate no mapping
		return sanitizeName(name), false
	}
	
	// Only return mapped=true for simple entries
	if entry.Simple() {
		promName, err := entry.PrometheusName(nm.strategy)
		if err != nil {
			// If there's an error in translation, fall back to sanitised name with mapped=false
			return sanitizeName(name), false
		}
		return promName, true
	}
	
	// For non-simple entries, return the sanitised name with mapped=false
	return sanitizeName(name), false
}

// sanitizeName sanitises a name to be valid for Prometheus.
func sanitizeName(name string) string {
	// Simple implementation - replace invalid characters with underscores
	result := ""
	for _, char := range name {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') || char == '_' || char == '.' {
			result += string(char)
		} else {
			result += "_"
		}
	}
	return result
}