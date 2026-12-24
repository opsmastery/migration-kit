package grafana

import (
	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/target/events"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

// Note codes for panels that read logs or spans, from package events.
const (
	NoteEventInterval    = events.NoteEventInterval
	NoteEventWholeRange  = events.NoteEventWholeRange
	NoteEventPanelType   = events.NoteEventPanelType
	NoteEventQueryFailed = events.NoteEventQueryFailed
)

// Datasource variable names for Loki and Tempo panels. The Prometheus one
// is "datasource".
const (
	lokiVariable  = "loki_datasource"
	tempoVariable = "tempo_datasource"
)

// EventOptions are Grafana's windows: its auto interval and the dashboard
// range. Grafana's Tempo data source runs TraceQL metrics queries.
var EventOptions = events.Options{
	Writer:       "Grafana",
	Interval:     "$__auto",
	IntervalNote: "Each point covers Grafana's auto interval, which need not match Datadog's rollup interval, so per-point counts can differ by a constant factor.",
	Range:        "$__range",
	Spans:        true,
}

// TranslateEvents is the prometheus.Options.Events hook for Grafana: log
// panels to LogQL, span panels to TraceQL metrics.
func TranslateEvents(p ir.Panel) prometheus.PanelResult { return events.Translate(p, EventOptions) }

func eventUnit(p ir.Panel, r prometheus.PanelResult) string { return events.Unit(p, r) }
