package prometheus

import (
	"testing"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/lang"
)

func pq(t *testing.T, name, text string) ir.PanelQuery {
	t.Helper()
	e, err := lang.ParseDatadogQuery(text)
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return ir.PanelQuery{Name: name, Query: ir.Query{Language: "datadog-query", Text: text, Signal: ir.SignalMetrics, Expr: e}}
}

func TestTranslatePanel(t *testing.T) {
	// Classic multi-query panel: one target per query.
	r := TranslatePanel(ir.Panel{Type: ir.PanelTimeseries, Grade: ir.GradeApproximate, Queries: []ir.PanelQuery{
		pq(t, "q1", "avg:system.load.1{env:$env} by {host}"),
		pq(t, "q2", "sum:http.requests{*}.as_rate()"),
	}}, Options{})
	if r.Grade != ir.GradeApproximate || len(r.Targets) != 2 {
		t.Fatalf("%+v", r)
	}
	if want := `avg by (host) (system_load_1{env=~"$env"})`; r.Targets[0].Expr != want {
		t.Errorf("q1 = %s, want %s", r.Targets[0].Expr, want)
	}
	if !hasCode(r.Notes, NoteTemplateVariable) {
		t.Errorf("notes %v lack %s", r.Notes, NoteTemplateVariable)
	}

	// Formula panel: one target per formula, queries hidden.
	r = TranslatePanel(ir.Panel{Type: ir.PanelTimeseries, Grade: ir.GradeApproximate, Queries: []ir.PanelQuery{
		pq(t, "a", "sum:errors{*}.as_count()"), pq(t, "b", "sum:hits{*}.as_count()"),
	}, Formulas: []string{"100 * a / b"}}, Options{SampleInterval: 15 * time.Second})
	if r.Grade != ir.GradeApproximate || len(r.Targets) != 1 || r.Targets[0].Ref != "f1" {
		t.Fatalf("%+v", r)
	}
	if want := `100 * sum(increase(errors[1m])) / sum(increase(hits[1m]))`; r.Targets[0].Expr != want {
		t.Errorf("formula = %s, want %s", r.Targets[0].Expr, want)
	}

	// A query the writer cannot translate makes the panel manual with a note.
	r = TranslatePanel(ir.Panel{Type: ir.PanelTimeseries, Grade: ir.GradeApproximate, Queries: []ir.PanelQuery{
		pq(t, "q1", "anomalies(sum:orders{*}, 'basic', 2)"),
	}}, Options{})
	if r.Grade != ir.GradeManual || len(r.Targets) != 0 || !hasCode(r.Notes, NotePanelQueryFailed) {
		t.Errorf("anomalies: %+v", r)
	}

	if r := TranslatePanel(ir.Panel{Type: ir.PanelText, Text: "hi"}, Options{}); r.Grade != ir.GradeExact {
		t.Errorf("text: %+v", r)
	}
	if r := TranslatePanel(ir.Panel{Type: ir.PanelUnsupported, Source: "iframe"}, Options{}); r.Grade != ir.GradeManual || len(r.Notes) == 0 {
		t.Errorf("unsupported: %+v", r)
	}
	if r := TranslatePanel(ir.Panel{Type: ir.PanelTimeseries, Grade: ir.GradeApproximate, Queries: []ir.PanelQuery{pq(t, "a", "sum:x{*}")}, Formulas: []string{"a + c"}}, Options{}); r.Grade != ir.GradeManual {
		t.Errorf("bad formula: %+v", r)
	}
}

func hasCode(ns []ir.Note, code string) bool {
	for _, n := range ns {
		if n.Code == code {
			return true
		}
	}
	return false
}

// A target whose counter read is widened records the range, for panel
// parity; one read at the step records none.
func TestPanelTargetRange(t *testing.T) {
	p := ir.Panel{Type: ir.PanelTimeseries, Grade: ir.GradeApproximate, Queries: []ir.PanelQuery{
		pq(t, "a", "sum:hits{*}.as_count()"), pq(t, "b", "avg:system.load.1{*}"),
	}}
	r := TranslatePanel(p, Options{})
	if len(r.Targets) != 2 || r.Targets[0].Range != 4*time.Minute || r.Targets[1].Range != 0 {
		t.Fatalf("default sample interval: %+v", r.Targets)
	}
	if r := TranslatePanel(p, Options{SampleInterval: 15 * time.Second}); r.Targets[0].Range != 0 {
		t.Errorf("15s samples: range %s, want none", r.Targets[0].Range)
	}
}

func TestSmoothable(t *testing.T) {
	w := []ir.Note{{Code: NoteCounterRangeWidened}}
	for expr, want := range map[string]string{
		`sum(rate(hits[4m]) * 60)`:                            "4m0s sum",
		`sum by (service) (rate(hits[4m]))`:                   "4m0s avg",
		`rate(hits[4m]) * 60`:                                 "4m0s sum",
		`sum(rate(errs[4m]) * 60) / sum(rate(hits[4m]) * 60)`: "0s ",
		`avg(rate(hits[4m]))`:                                 "0s ",
		`sum(rate(hits[4m]) * 60) + sum(load)`:                "0s ",
		`delta(temp[4m]) / 4`:                                 "0s ",
	} {
		r, roll := smoothable(expr, w, time.Minute)
		if got := r.String() + " " + roll; got != want {
			t.Errorf("%s: %q, want %q", expr, got, want)
		}
	}
	if r, _ := smoothable(`sum(rate(hits[4m]) * 60)`, nil, time.Minute); r != 0 {
		t.Error("no widened note: smoothed anyway")
	}
}
