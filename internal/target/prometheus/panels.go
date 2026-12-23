package prometheus

import (
	"fmt"
	"strings"
	"time"

	"github.com/opsmastery/migration-kit/internal/grade"
	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/lang"
	"github.com/prometheus/prometheus/promql/parser"
)

// Note codes for dashboard panels.
const (
	NotePanelUnsupported = "PANEL_UNSUPPORTED"
	NotePanelQueryFailed = "PANEL_QUERY_UNTRANSLATED"
	// NoteEventPanelText: the panel reads logs or spans and the format
	// being written has no Loki or Tempo panel.
	NoteEventPanelText = "EVENT_PANEL_AS_TEXT"
)

// PanelTarget is one PromQL query of a translated panel.
type PanelTarget struct {
	// Ref is the query's name in the source ("a", "q1") or, for a formula,
	// "f1", "f2"...
	Ref string
	// Legend is the source formula or query text, for the series legend.
	Legend string
	Expr   string
	// Labels are the tags written under another label than plain
	// sanitising gives (tag → label), for panel parity.
	Labels map[string]string `json:",omitempty"`
	// Range and RangeRollup are set when the target is one widened counter
	// read (COUNTER_RANGE_WIDENED), aggregated or scaled by a constant:
	// the per-step value averaged over Range. Panel parity then averages
	// the Datadog side, pinned to the step with .rollup(RangeRollup), the
	// same way. Other shapes (ratios, gauges mixed in) are not averaged.
	Range       time.Duration `json:",omitempty"`
	RangeRollup string        `json:",omitempty"`
	// Widened is set when any read in the target is widened, smoothable
	// or not.
	Widened bool `json:",omitempty"`
	// Datasource is the backend Expr is written for: empty for
	// Prometheus (PromQL), "loki" (LogQL) or "tempo" (TraceQL).
	Datasource string `json:",omitempty"`
	// Instant is set when the query is evaluated once over the dashboard's
	// time range, not per step.
	Instant bool `json:",omitempty"`
}

// PanelResult is a translated panel. Panels with a manual grade have no
// targets; writers render them as text holding the original queries.
type PanelResult struct {
	Targets []PanelTarget
	Grade   ir.Grade
	Notes   []ir.Note
}

// TranslatePanel translates the queries, or the formulas when present, of
// one dashboard panel. Text panels are exact; groups are not translated
// here (writers recurse into their children); unsupported panels are
// manual. The panel's grade is the worst of the reader's grade and every
// target's.
func TranslatePanel(p ir.Panel, opts Options) PanelResult {
	opts = opts.withDefaults()
	res := PanelResult{Notes: append([]ir.Note(nil), p.Notes...)}
	switch p.Type {
	case ir.PanelText:
		res.Grade = ir.GradeExact
		return res
	case ir.PanelGroup:
		res.Grade = p.Grade
		return res
	case ir.PanelUnsupported:
		res.Grade = ir.GradeManual
		if len(res.Notes) == 0 {
			res.Notes = append(res.Notes, ir.Note{Code: NotePanelUnsupported, Message: fmt.Sprintf("The %s panel has no equivalent.", p.Source)})
		}
		return res
	}
	if p.Grade == ir.GradeManual {
		res.Grade = ir.GradeManual
		return res
	}
	if IsEventPanel(p) {
		if opts.Events != nil {
			return opts.Events(p)
		}
		return manualPanel(res, NoteEventPanelText, "The panel reads %s, and this format has no %s panel; it is kept as text. Write the dashboard for Grafana (--dashboards grafana) to query it there.", eventSignals(p), eventBackends(p))
	}

	type job struct {
		ref, legend string
		expr        *ir.Expr
	}
	var jobs []job
	if len(p.Formulas) == 0 {
		for _, q := range p.Queries {
			jobs = append(jobs, job{q.Name, q.Query.Text, q.Query.Expr})
		}
	} else {
		exprs := map[string]*ir.Expr{}
		for _, q := range p.Queries {
			exprs[q.Name] = q.Query.Expr
		}
		for i, f := range p.Formulas {
			e, err := lang.ParseDatadogFormula(f, exprs)
			if err != nil {
				return manualPanel(res, NotePanelQueryFailed, "Formula %q: %v", f, err)
			}
			jobs = append(jobs, job{fmt.Sprintf("f%d", i+1), f, e})
		}
	}
	if len(jobs) == 0 {
		return manualPanel(res, NotePanelQueryFailed, "The panel has no query to translate.")
	}

	grades := []ir.Grade{ir.GradeApproximate}
	if p.Grade != "" {
		grades = append(grades, p.Grade)
	}
	seen := map[string]bool{}
	for _, n := range res.Notes {
		seen[n.Code] = true
	}
	for _, j := range jobs {
		if j.expr == nil {
			return manualPanel(res, NotePanelQueryFailed, "Query %s did not parse.", j.ref)
		}
		promql, notes, g, lbls, err := translateExpr(j.expr, opts)
		if err != nil || g == ir.GradeManual {
			for _, n := range notes {
				if !seen[n.Code] {
					res.Notes = append(res.Notes, n)
					seen[n.Code] = true
				}
			}
			msg := "see the notes"
			if err != nil {
				msg = err.Error()
			}
			return manualPanel(res, NotePanelQueryFailed, "Query %s (%s) has no safe PromQL translation: %s.", j.ref, shortText(j.legend), msg)
		}
		for _, n := range notes {
			if !seen[n.Code] {
				res.Notes = append(res.Notes, n)
				seen[n.Code] = true
			}
		}
		grades = append(grades, g)
		rng, rollup := smoothable(promql, notes, opts.withDefaults().Step)
		widened := false
		for _, n := range notes {
			widened = widened || n.Code == NoteCounterRangeWidened
		}
		res.Targets = append(res.Targets, PanelTarget{Ref: j.ref, Legend: j.legend, Expr: promql, Labels: lbls, Range: rng, RangeRollup: rollup, Widened: widened})
	}
	worst, err := grade.Worst(grades...)
	if err != nil {
		worst = ir.GradeManual
	}
	res.Grade = worst
	return res
}

func manualPanel(res PanelResult, code, format string, args ...any) PanelResult {
	res.Targets = nil
	res.Grade = ir.GradeManual
	res.Notes = append(res.Notes, ir.Note{Code: code, Message: fmt.Sprintf(format, args...)})
	return res
}

func shortText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 120 {
		s = s[:117] + "..."
	}
	return s
}

// LabelName is the Prometheus label a Datadog tag key is written as.
func LabelName(tag string) string { return sanitise(tag, false) }

// TranslatedPanel is a panel with its translation. Groups carry their
// translated children.
type TranslatedPanel struct {
	Panel    ir.Panel
	Result   PanelResult
	Children []TranslatedPanel
}

// DashboardResult is a translated dashboard: the panel tree and the asset
// regraded by its worst panel, with panel notes rolled up once per code.
type DashboardResult struct {
	Asset  ir.Asset
	Panels []TranslatedPanel
}

// TranslateDashboard translates every panel of a dashboard asset. Both
// dashboard writers (Grafana, Perses) render from its result, so they agree
// on queries and grades.
func TranslateDashboard(a ir.Asset, opts Options) (DashboardResult, error) {
	if a.Kind != ir.KindDashboard {
		return DashboardResult{}, fmt.Errorf("prometheus: asset %s is a %s, not a dashboard", a.ID, a.Kind)
	}
	out := a
	out.Notes = append([]ir.Note(nil), a.Notes...)
	have := map[string]bool{}
	for _, n := range out.Notes {
		have[n.Code] = true
	}
	var grades []ir.Grade
	counts := map[ir.Grade]int{}
	codeCount := map[string]int{}
	codeFirst := map[string]string{}
	var codes []string

	var walk func([]ir.Panel) []TranslatedPanel
	walk = func(ps []ir.Panel) []TranslatedPanel {
		var tps []TranslatedPanel
		for _, p := range ps {
			if p.Type == ir.PanelGroup {
				tp := TranslatedPanel{Panel: p, Children: walk(p.Panels)}
				var cg []ir.Grade
				for _, c := range tp.Children {
					cg = append(cg, c.Result.Grade)
				}
				tp.Result.Grade = ir.GradeExact
				if len(cg) > 0 {
					tp.Result.Grade, _ = grade.Worst(cg...)
				}
				tp.Panel.Grade = tp.Result.Grade
				tps = append(tps, tp)
				continue
			}
			r := TranslatePanel(p, opts)
			p.Grade, p.Notes = r.Grade, r.Notes
			grades = append(grades, r.Grade)
			counts[r.Grade]++
			seen := map[string]bool{}
			for _, n := range r.Notes {
				if seen[n.Code] || have[n.Code] {
					continue
				}
				seen[n.Code] = true
				if codeCount[n.Code] == 0 {
					codes = append(codes, n.Code)
					codeFirst[n.Code] = fmt.Sprintf("%q: %s", p.Title, n.Message)
				}
				codeCount[n.Code]++
			}
			tps = append(tps, TranslatedPanel{Panel: p, Result: r})
		}
		return tps
	}
	res := DashboardResult{Panels: walk(a.Panels)}
	for _, c := range codes {
		out.Notes = append(out.Notes, ir.Note{Code: c, Message: fmt.Sprintf("%d panel(s). First, %s", codeCount[c], codeFirst[c])})
	}
	// Keep the IR panels in step with the translation.
	var sync func([]TranslatedPanel) []ir.Panel
	sync = func(tps []TranslatedPanel) []ir.Panel {
		var ps []ir.Panel
		for _, tp := range tps {
			p := tp.Panel
			if p.Type == ir.PanelGroup {
				p.Panels = sync(tp.Children)
			}
			ps = append(ps, p)
		}
		return ps
	}
	out.Panels = sync(res.Panels)
	if len(grades) == 0 {
		out.Grade = ir.GradeManual
		if len(out.Notes) == 0 {
			out.Notes = append(out.Notes, ir.Note{Code: NotePanelUnsupported, Message: "The dashboard has no panels."})
		}
	} else {
		g, err := grade.Worst(grades...)
		if err != nil {
			return DashboardResult{}, err
		}
		out.Grade = g
		// Replace the reader's panel summary with the translated counts.
		for i, n := range out.Notes {
			if n.Code == NotePanelGrades {
				out.Notes[i].Message = fmt.Sprintf("%d panels: %d exact, %d approximate, %d manual. The dashboard is graded by its worst panel.",
					len(grades), counts[ir.GradeExact], counts[ir.GradeApproximate], counts[ir.GradeManual])
			}
		}
	}
	res.Asset = out
	if err := out.ValidateGraded(); err != nil {
		return DashboardResult{}, fmt.Errorf("prometheus: %w", err)
	}
	return res, nil
}

// NotePanelGrades is the reader's per-dashboard panel summary note.
const NotePanelGrades = "PANEL_GRADES"

// smoothable reports the widened range of a target that is a single
// counter read, rate(x[R]) or rate(x[R]) * step seconds (the count per
// step; any other constant is not smoothed),
// under any aggregations, and the Datadog rollup that matches its
// per-step value: sum for a count, avg for a rate. Anything else returns
// zero: the mean of a ratio or of a gauge mix is not what PromQL computes.
func smoothable(promql string, notes []ir.Note, step time.Duration) (time.Duration, string) {
	widened := false
	for _, n := range notes {
		widened = widened || n.Code == NoteCounterRangeWidened
	}
	if !widened {
		return 0, ""
	}
	e, err := ParsePromQL(promql)
	if err != nil {
		return 0, ""
	}
	scaled := false
	for {
		switch x := e.(type) {
		case *parser.AggregateExpr:
			if x.Op != parser.SUM {
				return 0, ""
			}
			e = x.Expr
			continue
		case *parser.ParenExpr:
			e = x.Expr
			continue
		case *parser.BinaryExpr:
			if scaled || x.Op != parser.MUL {
				return 0, ""
			}
			if n, ok := x.RHS.(*parser.NumberLiteral); !ok || n.Val != step.Seconds() {
				return 0, ""
			}
			scaled, e = true, x.LHS
			continue
		case *parser.Call:
			if x.Func.Name != "rate" || len(x.Args) != 1 {
				return 0, ""
			}
			m, ok := x.Args[0].(*parser.MatrixSelector)
			if !ok {
				return 0, ""
			}
			if scaled {
				return m.Range, "sum"
			}
			return m.Range, "avg"
		default:
			return 0, ""
		}
	}
}

// IsEventPanel reports whether a panel reads logs or spans: a log list, or
// a panel whose queries all read logs or spans.
func IsEventPanel(p ir.Panel) bool {
	if p.Type == ir.PanelLogs {
		return true
	}
	if len(p.Queries) == 0 {
		return false
	}
	for _, q := range p.Queries {
		if q.Query.Signal != ir.SignalLogs && q.Query.Signal != ir.SignalTraces {
			return false
		}
	}
	return true
}

func eventSignals(p ir.Panel) string {
	if p.Type != ir.PanelLogs && len(p.Queries) > 0 && p.Queries[0].Query.Signal == ir.SignalTraces {
		return "spans"
	}
	return "logs"
}

func eventBackends(p ir.Panel) string {
	if eventSignals(p) == "spans" {
		return "Tempo"
	}
	return "Loki"
}
