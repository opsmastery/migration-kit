package events_test

import (
	"strings"
	"testing"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/target/events"
	"github.com/opsmastery/migration-kit/internal/target/grafana"
	"github.com/opsmastery/migration-kit/internal/target/perses"
)

func panel(t ir.PanelType, text string) ir.Panel {
	return ir.Panel{Type: t, Grade: ir.GradeApproximate, Queries: []ir.PanelQuery{
		{Name: "a", Query: ir.Query{Language: "datadog-query", Text: text, Signal: ir.SignalLogs}},
	}}
}

var writers = []struct {
	name   string
	opts   events.Options
	window string
}{
	{"Grafana", grafana.EventOptions, "$__auto"},
	{"Perses", perses.EventOptions, "1m"},
}

// The reader grades a variable in the group-by or the measure manual. A
// snapshot read before it did can still hold one: both writers refuse it.
func TestVariableOutsideSearch(t *testing.T) {
	for _, w := range writers {
		for _, c := range []struct{ text, words string }{
			{`logs("status:error").rollup("count").by("service,$env")`, "groups by $env"},
			{`logs("status:error").rollup("avg","@$m")`, "measures @$m"},
			{`trace-analytics("service:web").rollup("count").by("$env")`, "groups by $env"},
		} {
			r := events.Translate(panel(ir.PanelTimeseries, c.text), w.opts)
			if r.Grade != ir.GradeManual || len(r.Targets) != 0 || len(r.Notes) != 1 ||
				r.Notes[0].Code != events.NoteEventQueryFailed || !strings.Contains(r.Notes[0].Message, c.words) {
				t.Errorf("%s: %s: grade %s, targets %v, notes %v", w.name, c.text, r.Grade, r.Targets, r.Notes)
			}
		}
		// A variable in the index is dropped with every index, and noted.
		r := events.Translate(panel(ir.PanelTimeseries, `logs("service:web").index("$idx").rollup("count")`), w.opts)
		found := false
		for _, n := range r.Notes {
			found = found || (n.Code == "LOG_INDEX_IGNORED" && strings.Contains(n.Message, "$idx"))
		}
		want := `sum(count_over_time({service_name="web"} [` + w.window + `]))`
		if r.Grade != ir.GradeApproximate || len(r.Targets) != 1 || !found || r.Targets[0].Expr != want {
			t.Errorf("%s: index: grade %s, targets %v, notes %v", w.name, r.Grade, r.Targets, r.Notes)
		}
	}
}

// Each writer gets the variable form its own tool fills in, and a note
// that names that tool and no other.
func TestVariableFormPerWriter(t *testing.T) {
	const text = `logs("service:web env:$env").rollup("count")`
	for _, c := range []struct {
		opts        events.Options
		expr        string
		says, never string
	}{
		{grafana.EventOptions, "sum(count_over_time({service_name=\"web\", deployment_environment=~`${env:regex}`} [$__auto]))", "Grafana fills in", "Perses"},
		{perses.EventOptions, "sum(count_over_time({service_name=\"web\", deployment_environment=~`${env}`} [1m]))", "Perses does not escape", "Grafana"},
	} {
		r := events.Translate(panel(ir.PanelTimeseries, text), c.opts)
		if r.Grade != ir.GradeApproximate || len(r.Targets) != 1 || r.Targets[0].Expr != c.expr {
			t.Fatalf("%s: grade %s, targets %v, want %s", c.opts.Writer, r.Grade, r.Targets, c.expr)
		}
		said := false
		for _, n := range r.Notes {
			said = said || strings.Contains(n.Message, c.says)
			if strings.Contains(n.Message, c.never) {
				t.Errorf("%s: note %s names %s: %s", c.opts.Writer, n.Code, c.never, n.Message)
			}
		}
		if !said {
			t.Errorf("%s: no note says %q: %v", c.opts.Writer, c.says, r.Notes)
		}
	}
}

// Perses gives a Loki query no step, so a time series counts a fixed
// minute. The note has to say what that does when the points are further
// apart or closer than a minute.
func TestPersesIntervalNote(t *testing.T) {
	r := events.Translate(panel(ir.PanelTimeseries, `logs("service:web").rollup("count")`), perses.EventOptions)
	for _, n := range r.Notes {
		if n.Code != events.NoteEventInterval {
			continue
		}
		for _, words := range []string{"minute before it", "more than a minute apart", "not counted", "more than one point"} {
			if !strings.Contains(n.Message, words) {
				t.Errorf("%s lacks %q: %s", n.Code, words, n.Message)
			}
		}
		return
	}
	t.Errorf("no %s note: %v", events.NoteEventInterval, r.Notes)
}
