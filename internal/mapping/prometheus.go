package mapping

import (
	"errors"
	"fmt"

	"github.com/prometheus/otlptranslator"

	"github.com/opsmastery/migration-kit/internal/ir"
)

// Strategy is how a Prometheus backend translates OTel metric names. The
// values are the ones Prometheus uses for otlp.translation_strategy.
type Strategy string

// Supported strategies. A test checks they equal otlptranslator's values.
const (
	UnderscoreEscapingWithSuffixes    Strategy = "UnderscoreEscapingWithSuffixes" // Prometheus default
	UnderscoreEscapingWithoutSuffixes Strategy = "UnderscoreEscapingWithoutSuffixes"
	NoUTF8EscapingWithSuffixes        Strategy = "NoUTF8EscapingWithSuffixes"
	NoTranslation                     Strategy = "NoTranslation"
)

func (s Strategy) valid() error {
	switch s {
	case UnderscoreEscapingWithSuffixes, UnderscoreEscapingWithoutSuffixes, NoUTF8EscapingWithSuffixes, NoTranslation:
		return nil
	}
	return fmt.Errorf("mapping: unknown translation strategy %q", s)
}

// PrometheusName is the metric name a Prometheus backend stores for the
// entry's OTel metric under the given strategy. For a histogram it is the
// base name, without _bucket, _sum or _count.
func (e Entry) PrometheusName(s Strategy) (string, error) {
	if err := s.valid(); err != nil {
		return "", err
	}
	var t otlptranslator.MetricType
	switch {
	case e.ToType == "gauge":
		t = otlptranslator.MetricTypeGauge
	case e.ToType == "sum" && e.Monotonic:
		t = otlptranslator.MetricTypeMonotonicCounter
	case e.ToType == "sum":
		t = otlptranslator.MetricTypeNonMonotonicCounter
	case e.ToType == "histogram":
		t = otlptranslator.MetricTypeHistogram
	default:
		return "", fmt.Errorf("mapping: %s has unknown to_type %q", e.From, e.ToType)
	}
	namer := otlptranslator.NewMetricNamer("", otlptranslator.TranslationStrategyOption(s))
	name, err := namer.Build(otlptranslator.Metric{Name: e.To, Unit: e.Unit, Type: t})
	if err != nil {
		return "", fmt.Errorf("mapping: Prometheus name for %s: %w", e.To, err)
	}
	return name, nil
}

// NameMapper is the shape of the PromQL writer's name mapper
// (internal/target/prometheus.NameMapper). It is repeated here so that
// mapping does not import the writer.
type NameMapper interface {
	MapMetric(vendorName string) (promName string, mapped bool)
}

// Namer adapts a Set to the writer's NameMapper for one vendor.
type Namer struct {
	set      *Set
	vendor   string
	strategy Strategy
	fallback NameMapper
}

// Namer returns a name mapper for vendor. Names without a simple entry are
// passed to fallback (normally the writer's SanitisingMapper) and always
// reported as unmapped.
func (s *Set) Namer(vendor string, strategy Strategy, fallback NameMapper) (Namer, error) {
	if err := strategy.valid(); err != nil {
		return Namer{}, err
	}
	if fallback == nil {
		return Namer{}, errors.New("mapping: Namer needs a fallback NameMapper")
	}
	return Namer{set: s, vendor: vendor, strategy: strategy, fallback: fallback}, nil
}

// MetricMapping returns how the vendor metric reads on the backend, for a
// writer that applies transforms (docs/design/mapping-transforms.md).
// ok is false when there is no entry, or the entry has Blockers.
func (n Namer) MetricMapping(name string) (ir.MetricMapping, bool) {
	e, ok := n.set.Lookup(n.vendor, name)
	if !ok || len(e.Blockers()) > 0 {
		return ir.MetricMapping{}, false
	}
	m, err := e.Mapping(n.strategy)
	if err != nil {
		return ir.MetricMapping{}, false
	}
	return m, true
}

// Mapping is the entry in the backend's names under strategy.
func (e Entry) Mapping(s Strategy) (ir.MetricMapping, error) {
	name, err := e.PrometheusName(s)
	if err != nil {
		return ir.MetricMapping{}, err
	}
	ln := otlptranslator.LabelNamer{UTF8Allowed: s == NoUTF8EscapingWithSuffixes || s == NoTranslation}
	label := func(attr string) (string, error) {
		l, err := ln.Build(attr)
		if err != nil {
			return "", fmt.Errorf("mapping: label name for %s: %w", attr, err)
		}
		return l, nil
	}
	m := ir.MetricMapping{Name: name, Pack: e.Pack, Scale: e.Scale, Read: e.read(),
		Gauge:     e.ToType == "gauge" || (e.ToType == "sum" && !e.Monotonic),
		Histogram: e.ToType == "histogram" && e.FromType == "distribution"}
	if m.Scale == 0 {
		m.Scale = 1
	}
	for k, v := range e.Where {
		l, err := label(k)
		if err != nil {
			return ir.MetricMapping{}, err
		}
		if m.Where == nil {
			m.Where = map[string]string{}
		}
		m.Where[l] = v
	}
	for k, op := range e.Fold {
		l, err := label(k)
		if err != nil {
			return ir.MetricMapping{}, err
		}
		if m.Fold == nil {
			m.Fold = map[string]string{}
		}
		m.Fold[l] = op
	}
	// Per-metric renames override pack-wide ones.
	for _, rs := range [][]Rename{e.PackAttributes, e.Attributes} {
		for _, r := range rs {
			l, err := label(r.To)
			if err != nil {
				return ir.MetricMapping{}, err
			}
			if m.Labels == nil {
				m.Labels = map[string]string{}
			}
			m.Labels[r.From] = l
			if r.Resource {
				if m.ResourceLabels == nil {
					m.ResourceLabels = map[string]string{}
				}
				m.ResourceLabels[l] = r.To
			} else {
				delete(m.ResourceLabels, l)
			}
		}
	}
	return m, nil
}

// MapMetric returns the Prometheus name and mapped=true only when the entry
// is Simple. Anything else would hide a change in meaning from a writer
// that only renames; the PromQL writer uses MetricMapping instead.
func (n Namer) MapMetric(name string) (string, bool) {
	if e, ok := n.set.Lookup(n.vendor, name); ok && e.Simple() {
		if prom, err := e.PrometheusName(n.strategy); err == nil {
			return prom, true
		}
	}
	prom, _ := n.fallback.MapMetric(name)
	return prom, false
}
