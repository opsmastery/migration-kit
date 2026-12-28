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
	b := &panelBuilder{vars: map[string]string{"env": "env", "svc": "service", "team": "", "Level": "status", "odd": "my tag", "attr": "@http.method"}}
	for _, c := range []struct{ in, want, why string }{
		{`$env status:error`, `env:$env status:error`, ""},
		{`env:$env.value`, `env:$env`, ""},
		{`env:$env`, `env:$env`, ""},
		{`-$env ($svc)`, `-env:$env (service:$svc)`, ""},
		{`NOT $env AND $svc`, `NOT env:$env AND service:$svc`, ""},
		{`$env $svc`, `env:$env service:$svc`, ""},
		{`$Level $attr`, `status:$Level @http.method:$attr`, ""},
		{`@user:$env.value`, `@user:$env`, ""},
		{`@team:$team.value`, `@team:$team`, ""},
		{`env:($env.value OR prod)`, `env:($env OR prod)`, ""},
		{`-env:($env.value OR $svc.value)`, `-env:($env OR $svc)`, ""},
		{`$env AND ($svc OR service:web)`, `env:$env AND (service:$svc OR service:web)`, ""},
		{`service:web "plain phrase"`, `service:web "plain phrase"`, ""},
		// A search that does not parse is left for the caller to report.
		{`service:(web`, `service:(web`, ""},

		{`service:$other`, "", "$other is not a template variable of the dashboard"},
		{`$other`, "", "$other is not a template variable of the dashboard"},
		{`$team`, "", "$team stands alone and the variable has no tag prefix"},
		{`$odd status:error`, "", `$odd stands alone and the variable's tag prefix "my tag" is not a plain search key`},
		// A bare $env.value is a free-text search for the value, whether or
		// not the variable has a prefix.
		{`$env.value`, "", "$env.value stands alone, which searches the message text for the variable's value; a variable is carried only as a whole value of a key"},
		{`$team.value status:error`, "", "$team.value stands alone, which searches the message text for the variable's value; a variable is carried only as a whole value of a key"},
		{`"deploy $env now"`, "", `the quoted phrase "deploy $env now" holds a $`},
		{`$env "deploy $env now"`, "", `the quoted phrase "deploy $env now" holds a $`},
		{`"$env deploy"`, "", `the quoted phrase "$env deploy" holds a $`},
		{`env:"$env.value"`, "", `the quoted value "$env.value" of env holds a $`},
		{`env:("$env" OR prod)`, "", `the quoted value "$env" of env holds a $`},
		{`env:($env OR prod)`, "", "$env among the values of env:(...) has no .value; Datadog documents $env as the tag with its value, and $env.value as the value"},
		{`env:pre$env`, "", `"pre$env" is not a whole value of a key`},
		{`a-$env`, "", `"a-$env" is not a whole value of a key`},
		{`service:$env*`, "", `"$env*" is not a whole value of a key`},
		{`env:$env.value*`, "", `"$env.value*" is not a whole value of a key`},
		{`price:$5`, "", `"$5" is not a whole value of a key`},
		{`@duration:>$env`, "", "$env stands in a range or comparison on @duration"},
		{`env:[$env TO z]`, "", "$env stands in a range or comparison on env"},
		{`@$team:foo`, "", "the key @$team holds a $"},
		{`$env.key:foo`, "", "the key $env.key holds a $"},
	} {
		got, why := b.resolveEventVariables(eventParts{search: c.in})
		if why != c.why || (why == "" && got != c.want) {
			t.Errorf("%s: got %q, %q; want %q, %q", c.in, got, why, c.want, c.why)
		}
	}
	// The group-by and the measure are checked too; an index is not, since
	// the writer drops every index with a note.
	for _, c := range []struct {
		e   eventParts
		why string
	}{
		{eventParts{search: "status:error", by: []string{"service", "$env"}}, "the group-by $env holds a $, and a variable that picks what to group by is not carried"},
		{eventParts{search: "status:error", agg: "avg", measure: "@$m"}, "the measure @$m holds a $"},
		{eventParts{search: "status:error", indexes: []string{"$idx"}}, ""},
	} {
		if _, why := b.resolveEventVariables(c.e); why != c.why {
			t.Errorf("%+v: why %q, want %q", c.e, why, c.why)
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

// A log query given as text has no search to resolve a variable in.
func TestEventQueryTextWithVariable(t *testing.T) {
	b := &panelBuilder{vars: map[string]string{"env": "env"}}
	for _, c := range []struct {
		text string
		ok   bool
		code string
	}{
		{`logs("env:prod").rollup("count")`, true, noteEventQuery},
		{`logs("env:$env").rollup("count")`, false, noteEventVariable},
		{`logs("status:error").rollup("count").by("$env")`, false, noteEventVariable},
		{`logs("env:$env`, false, noteParseError},
	} {
		var p ir.Panel
		if ok := b.addQuery(&p, map[string]bool{}, "a", "logs", c.text, nil); ok != c.ok || len(p.Notes) != 1 || p.Notes[0].Code != c.code ||
			len(p.Queries) != 1 || p.Queries[0].Query.Text != c.text {
			t.Errorf("%s: ok %v, notes %v, queries %+v", c.text, ok, p.Notes, p.Queries)
		}
	}
}

// A variable is resolved in the search alone: the index and the group-by
// keep their text, and a search that stays manual is stored as the source
// wrote it.
func TestEventVariablesKeepSourceText(t *testing.T) {
	widget := func(search string, indexes []string, by ...string) Widget {
		q := map[string]any{"name": "a", "data_source": "logs", "search": map[string]any{"query": search},
			"compute": map[string]any{"aggregation": "count"}}
		if indexes != nil {
			q["indexes"] = indexes
		}
		var gs []any
		for _, g := range by {
			gs = append(gs, map[string]any{"facet": g})
		}
		if gs != nil {
			q["group_by"] = gs
		}
		reqs, err := json.Marshal([]any{map[string]any{"queries": []any{q}}})
		if err != nil {
			t.Fatal(err)
		}
		return Widget{Definition: WidgetDefinition{Type: "timeseries", Title: search, Requests: reqs}}
	}
	d := Dashboard{ID: "d",
		TemplateVariables: []TemplateVariable{{Name: "env", Prefix: "env"}, {Name: "idx", Prefix: "index"}},
		Widgets: []Widget{
			widget(`"deploy $env now"`, nil),
			widget(`$env "deploy $env now"`, nil),
			widget(`env:($env OR prod)`, nil),
			widget(`status:error`, []string{"$idx"}, "$env"),
			widget(`$env status:error`, []string{"$idx"}, "service"),
			{Definition: WidgetDefinition{Type: "log_stream", Title: "stream", Query: json.RawMessage(`"$env \"deploy $env now\""`), Indexes: []string{"*"}}},
		}}
	ps, _, _ := dashboardPanels(d)
	for i, want := range []struct {
		text  string
		grade ir.Grade
	}{
		{`logs("\"deploy $env now\"").rollup("count")`, ir.GradeManual},
		{`logs("$env \"deploy $env now\"").rollup("count")`, ir.GradeManual},
		{`logs("env:($env OR prod)").rollup("count")`, ir.GradeManual},
		{`logs("status:error").index("$idx").rollup("count").by("$env")`, ir.GradeManual},
		{`logs("env:$env status:error").index("$idx").rollup("count").by("service")`, ir.GradeApproximate},
		{`logs("$env \"deploy $env now\"").index("*")`, ir.GradeManual},
	} {
		p := ps[i]
		if p.Grade != want.grade || len(p.Queries) != 1 || p.Queries[0].Query.Text != want.text {
			t.Errorf("%s: grade %s, queries %+v; want %s, %s", p.Title, p.Grade, p.Queries, want.grade, want.text)
		}
		if (p.Grade == ir.GradeManual) != hasNote(p.Notes, noteEventVariable) {
			t.Errorf("%s: grade %s with notes %v", p.Title, p.Grade, p.Notes)
		}
	}
}
