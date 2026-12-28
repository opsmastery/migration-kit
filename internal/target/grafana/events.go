package grafana

import (
	"fmt"
	"strings"

	"github.com/opsmastery/migration-kit/internal/grade"
	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/lang"
	"github.com/opsmastery/migration-kit/internal/target/loki"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
	"github.com/opsmastery/migration-kit/internal/target/tempo"
)

// Note codes for panels that read logs or spans.
const (
	// NoteEventInterval: a per-step count or aggregate uses Grafana's auto
	// interval, which need not match Datadog's rollup interval.
	NoteEventInterval = "EVENT_PANEL_INTERVAL"
	// NoteEventWholeRange: a single value or table is computed once over
	// the dashboard's time range.
	NoteEventWholeRange = "EVENT_PANEL_WHOLE_RANGE"
	// NoteEventPanelType: the panel type has no Loki or Tempo rendering
	// here.
	NoteEventPanelType = "EVENT_PANEL_TYPE_UNSUPPORTED"
	// NoteEventQueryFailed: a log or span query has no translation.
	NoteEventQueryFailed = "EVENT_QUERY_UNTRANSLATED"
)

// Datasource variable names for Loki and Tempo panels. The Prometheus one
// is "datasource".
const (
	lokiVariable  = "loki_datasource"
	tempoVariable = "tempo_datasource"
)

// TranslateEvents translates a panel whose queries read logs (to LogQL) or
// spans (to TraceQL metrics), or a log list (to a LogQL log query). It is
// the prometheus.Options.Events hook. The result is approximate at best:
// there is no LogQL or TraceQL engine in the build to check it against.
func TranslateEvents(p ir.Panel) prometheus.PanelResult {
	res := prometheus.PanelResult{Notes: append([]ir.Note(nil), p.Notes...)}
	seen := map[ir.Note]bool{}
	for _, n := range res.Notes {
		seen[n] = true
	}
	add := func(ns ...ir.Note) {
		for _, n := range ns {
			if !seen[n] {
				seen[n] = true
				res.Notes = append(res.Notes, n)
			}
		}
	}
	manual := func(ns ...ir.Note) prometheus.PanelResult {
		add(ns...)
		res.Targets, res.Grade = nil, ir.GradeManual
		return res
	}

	instant := false
	switch p.Type {
	case ir.PanelTimeseries, ir.PanelLogs:
	case ir.PanelStat, ir.PanelTable, ir.PanelToplist:
		instant = true
	default:
		return manual(ir.Note{Code: NoteEventPanelType, Message: fmt.Sprintf("A %s panel over logs or spans is not written; rebuild it by hand.", p.Type)})
	}

	queries := p.Queries
	if len(p.Formulas) > 0 {
		byName := map[string]ir.PanelQuery{}
		for _, q := range p.Queries {
			byName[q.Name] = q
		}
		queries = nil
		for _, f := range p.Formulas {
			q, ok := byName[strings.TrimSpace(f)]
			if !ok {
				return manual(ir.Note{Code: NoteEventQueryFailed, Message: fmt.Sprintf("Formula %q is not one of the panel's queries; formulas over logs or spans are not translated.", f)})
			}
			queries = append(queries, q)
		}
	}
	if len(queries) == 0 {
		return manual(ir.Note{Code: NoteEventQueryFailed, Message: "The panel has no query."})
	}

	window := "$__auto"
	if instant {
		window = "$__range"
	}
	for _, q := range queries {
		m, err := lang.ParseDatadogEventQuery(q.Query.Text)
		if err != nil {
			return manual(ir.Note{Code: NoteEventQueryFailed, Message: fmt.Sprintf("Query %s could not be parsed: %v", q.Name, err)})
		}
		// The reader grades these manual. A snapshot read before it did
		// can still hold one, and a $ is no field name.
		for _, g := range m.By {
			if strings.Contains(g, "$") {
				return manual(ir.Note{Code: NoteEventQueryFailed, Message: fmt.Sprintf("Query %s groups by %s, which holds a template variable; a variable that picks what to group by is not carried.", q.Name, g)})
			}
		}
		if strings.Contains(m.Measure, "$") {
			return manual(ir.Note{Code: NoteEventQueryFailed, Message: fmt.Sprintf("Query %s measures %s, which holds a template variable.", q.Name, m.Measure)})
		}
		t := prometheus.PanelTarget{Ref: q.Name, Legend: q.Query.Text, Instant: instant}
		switch {
		case p.Type == ir.PanelLogs:
			if m.Source != lang.SourceLogs {
				return manual(ir.Note{Code: NoteEventQueryFailed, Message: fmt.Sprintf("Query %s of a log list reads %s.", q.Name, m.Source)})
			}
			s := loki.TranslateSearchWith(m.Query, loki.Options{Variables: true})
			if len(s.Blockers) > 0 {
				return manual(s.Blockers...)
			}
			if len(m.Indexes) > 1 || (len(m.Indexes) == 1 && m.Indexes[0] != "*") {
				add(ir.Note{Code: loki.NoteIndexIgnored, Message: fmt.Sprintf("Datadog log indexes (%s) have no Loki equivalent and were ignored.", strings.Join(m.Indexes, ", "))})
			}
			add(s.Notes...)
			t.Expr, t.Datasource = s.Query, "loki"
		case m.Source == lang.SourceLogs:
			m.Window = window
			r := loki.TranslateMonitorWith(m, loki.Options{Variables: true})
			if len(r.Blockers) > 0 {
				return manual(r.Blockers...)
			}
			add(r.Notes...)
			t.Expr, t.Datasource = r.Query, "loki"
		default:
			s := tempo.TranslateSearchWith(m.Query, tempo.Options{Variables: true})
			if len(s.Blockers) > 0 {
				return manual(s.Blockers...)
			}
			metrics, err := tempo.MetricsQuery(m, s.Query)
			if err != nil {
				return manual(append(s.Notes, ir.Note{Code: tempo.NoteRollupUnsupported, Message: fmt.Sprintf("Query %s: %v. The span search in TraceQL is %s.", q.Name, err, s.Query)})...)
			}
			add(s.Notes...)
			if m.Measure == "@duration" {
				add(ir.Note{Code: tempo.NoteDurationSeconds, Message: "TraceQL metrics return durations in seconds; Datadog shows span durations from nanoseconds. The panel unit is set to seconds."})
			}
			t.Expr, t.Datasource = metrics, "tempo"
		}
		if p.Type != ir.PanelLogs {
			if instant {
				add(ir.Note{Code: NoteEventWholeRange, Message: "The value is computed once over the dashboard's time range ($__range), as Datadog computes a scalar widget over its time frame."})
			} else {
				add(ir.Note{Code: NoteEventInterval, Message: "Each point covers Grafana's auto interval, which need not match Datadog's rollup interval, so per-point counts can differ by a constant factor."})
			}
		}
		res.Targets = append(res.Targets, t)
	}
	g, err := grade.Worst(ir.GradeApproximate, gradeOr(p.Grade))
	if err != nil {
		g = ir.GradeManual
	}
	res.Grade = g
	return res
}

func gradeOr(g ir.Grade) ir.Grade {
	if g == "" {
		return ir.GradeApproximate
	}
	return g
}

// eventUnit is the unit of a panel whose targets read span durations.
func eventUnit(p ir.Panel, r prometheus.PanelResult) string {
	for _, n := range r.Notes {
		if n.Code == tempo.NoteDurationSeconds {
			return "s"
		}
	}
	return p.Unit
}
