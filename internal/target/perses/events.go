package perses

import (
	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/target/events"
	"github.com/opsmastery/migration-kit/internal/target/loki"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

// EventOptions are the windows Perses fills in for a Loki query. Perses
// gives every plugin the dashboard range in milliseconds (__range_ms), but
// only Prometheus queries get a per-step interval, so a time series counts
// a fixed minute. The Perses Tempo plugin searches traces and has no
// TraceQL metrics query, so span panels stay text. A template variable is
// written as ${name}, not Grafana's ${name:regex}: see loki.FillPerses.
var EventOptions = events.Options{
	Writer:       "Perses",
	Interval:     "1m",
	IntervalNote: "Each point counts the minute before it. Perses picks the step between points from the time range and the panel's width and gives it to Prometheus queries only, so the window cannot follow it: when the points are more than a minute apart, the logs between them are not counted, and when they are closer, a log is counted in more than one point. Datadog's rollup interval grows with the time frame, so per-point counts also differ by a constant factor.",
	Range:        "${__range_ms}ms",
	Spans:        false,
	Filler:       loki.FillPerses,
}

// TranslateEvents is the prometheus.Options.Events hook for Perses: log
// panels to LogQL. Span panels are manual.
func TranslateEvents(p ir.Panel) prometheus.PanelResult { return events.Translate(p, EventOptions) }
