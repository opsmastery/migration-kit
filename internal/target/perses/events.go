package perses

import (
	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/target/events"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

// EventOptions are the windows Perses fills in for a Loki query. Perses
// gives every plugin the dashboard range in milliseconds (__range_ms), but
// only Prometheus queries get a per-step interval, so a time series counts
// a fixed minute. The Perses Tempo plugin searches traces and has no
// TraceQL metrics query, so span panels stay text.
var EventOptions = events.Options{
	Writer:       "Perses",
	Interval:     "1m",
	IntervalNote: "Each point covers the minute before it: Perses gives a per-step interval only to Prometheus queries. Datadog's rollup interval grows with the time frame, so per-point counts can differ by a constant factor.",
	Range:        "${__range_ms}ms",
	Spans:        false,
}

// TranslateEvents is the prometheus.Options.Events hook for Perses: log
// panels to LogQL. Span panels are manual.
func TranslateEvents(p ir.Panel) prometheus.PanelResult { return events.Translate(p, EventOptions) }
