package datadog

import (
	"encoding/json"
	"testing"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/lang"
)

// The reader writes log and span widget queries in monitor syntax; the
// search, indexes, rollup and facets read back unchanged, quotes and
// backslashes included.
func TestEventTextRoundTrip(t *testing.T) {
	search := `service:web "connection \"reset\"" @path:C\\tmp`
	q := widgetQuery{Name: "a", DataSource: "spans", Indexes: []string{"main", "audit"}}
	q.Search = &struct {
		Query string `json:"query"`
	}{search}
	q.Compute = &struct {
		Aggregation string `json:"aggregation"`
		Metric      string `json:"metric,omitempty"`
	}{"pc99", "@duration"}
	q.GroupBy = []struct {
		Facet string `json:"facet"`
	}{{"service"}, {"@http.method"}}
	m, err := lang.ParseDatadogEventQuery(q.text())
	if err != nil {
		t.Fatalf("%s: %v", q.text(), err)
	}
	if m.Source != lang.SourceTraceAnalytics || m.Search != search || m.Rollup != "pc99" || m.Measure != "@duration" ||
		len(m.Indexes) != 2 || len(m.By) != 2 || m.By[1] != "@http.method" {
		t.Errorf("round trip of %s: %+v", q.text(), m)
	}
}

func TestLogStreamWidget(t *testing.T) {
	d := Dashboard{ID: "d", Widgets: []Widget{
		{Definition: WidgetDefinition{Type: "log_stream", Title: "errors", Query: json.RawMessage(`"service:web status:error"`), Indexes: []string{"*"}}},
		{Definition: WidgetDefinition{Type: "log_stream", Title: "all"}},
		{Definition: WidgetDefinition{Type: "log_stream", Title: "odd", Query: json.RawMessage(`{"q":1}`)}},
	}}
	ps, _, qs := dashboardPanels(d)
	if len(ps) != 3 || len(qs) != 2 {
		t.Fatalf("%d panels, %d queries", len(ps), len(qs))
	}
	if ps[0].Type != ir.PanelLogs || ps[0].Grade != ir.GradeApproximate || ps[0].Queries[0].Query.Text != `logs("service:web status:error").index("*")` {
		t.Errorf("errors: %+v", ps[0])
	}
	if ps[1].Grade != ir.GradeApproximate || ps[1].Queries[0].Query.Text != `logs("")` {
		t.Errorf("all: %+v", ps[1])
	}
	if ps[2].Grade != ir.GradeManual || !hasNote(ps[2].Notes, noteNoQuery) {
		t.Errorf("odd: %+v", ps[2])
	}
}

// A widget type that uses "query" for an object still decodes.
func TestWidgetQueryObject(t *testing.T) {
	var w Widget
	if err := json.Unmarshal([]byte(`{"definition":{"type":"event_stream","query":{"data_source":"x"}}}`), &w); err != nil {
		t.Fatal(err)
	}
}

// A log or span search variable becomes key:$name, using the variable's
// prefix when it stands alone; anything else says why it stays manual.
func TestResolveEventVariables(t *testing.T) {
	b := &panelBuilder{vars: map[string]string{"env": "env", "svc": "service", "team": ""}}
	for _, c := range []struct{ in, want, why string }{
		{`logs("$env status:error")`, `logs("env:$env status:error")`, ""},
		{`logs("env:$env.value")`, `logs("env:$env")`, ""},
		{`logs("-$env ($svc)")`, `logs("-env:$env (service:$svc)")`, ""},
		{`logs("$env $svc")`, `logs("env:$env service:$svc")`, ""},
		{`logs("@user:$env.value")`, `logs("@user:$env")`, ""},
		{`logs("a-$env")`, `logs("a-$env")`, ""},
		{`logs("service:$other")`, "", "$other is not a template variable of the dashboard"},
		{`logs("$team")`, "", "$team stands alone and the variable has no tag prefix"},
		{`logs("$env.value")`, "", "$env.value stands alone and the variable has no tag prefix"},
	} {
		got, why := b.resolveEventVariables(c.in)
		if why != c.why || (why == "" && got != c.want) {
			t.Errorf("%s: got %q, %q; want %q, %q", c.in, got, why, c.want, c.why)
		}
	}
	for _, c := range []struct {
		search string
		ok     bool
	}{
		{`env:$env service:web`, true},
		{`-env:($env OR prod)`, true},
		{`"deploy $env"`, false},
		{`env:pre$env`, false},
		{`a-$env`, false},
		{`@duration:>$env`, false},
	} {
		e, err := lang.ParseDatadogSearch(c.search)
		if err != nil {
			t.Fatalf("%s: %v", c.search, err)
		}
		if why := eventVariableProblem(e); (why == "") != c.ok {
			t.Errorf("%s: problem %q, want ok=%v", c.search, why, c.ok)
		}
	}
}
