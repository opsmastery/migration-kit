// Package mapping loads mapping packs: files that map a vendor's metric
// names to the OpenTelemetry metrics the Collector produces, with the unit
// scale, the attribute values that select a split, and attribute renames.
// The format is specified in mappings/README.md.
//
// A Set answers three questions:
//
//   - Lookup: what does this vendor metric become?
//   - PrometheusName: what name does a Prometheus backend store for it?
//     (computed with github.com/prometheus/otlptranslator)
//   - Unmapped: which metric names in a snapshot have no entry, or have one
//     that needs a transform?
//
// Namer adapts a Set to the PromQL writer's NameMapper. It reports
// mapped=true only for entries where the name is the only change
// (Entry.Simple). The writer can't yet apply a scale to thresholds, add
// where matchers or rename labels, so claiming such a name was mapped would
// hide a change in meaning: a percent threshold compared against a 0–1
// ratio never fires. For every other entry the Namer returns the fallback
// mapper's name with mapped=false, and the writer keeps its
// METRIC_NAME_UNMAPPED note.
package mapping
