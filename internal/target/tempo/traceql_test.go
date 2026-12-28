package tempo

import (
	"strings"
	"testing"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/lang"
)

func monitor(query string) ir.Asset {
	return ir.Asset{
		ID: "datadog-monitor-1", Kind: ir.KindMonitor, Title: "m",
		Origin:  ir.Origin{Vendor: "datadog", ID: "1", Name: "m"},
		Queries: []ir.Query{{Language: "datadog-query", Text: query, Signal: ir.SignalTraces}},
		Grade:   ir.GradeApproximate,
		Notes:   []ir.Note{{Code: "QUERY_PARSED_UNVERIFIED", Message: "parsed"}},
	}
}

func TestIsTraceMonitor(t *testing.T) {
	for q, want := range map[string]bool{
		`trace-analytics("service:web").last("5m") > 1`:                 true,
		`trace-analytics("service:(web").last("5m") > 1`:                true,
		`logs("service:web").last("5m") > 1`:                            false,
		"avg(last_5m):avg:trace.http.request.duration{service:web} > 1": false,
	} {
		if got := IsTraceMonitor(monitor(q)); got != want {
			t.Errorf("IsTraceMonitor(%q) = %v, want %v", q, got, want)
		}
	}
}

func TestTranslateMonitorKeepsReaderManual(t *testing.T) {
	a := monitor(`trace-analytics("service:(web").last("5m") > 1`)
	a.Grade = ir.GradeManual
	a.Notes = []ir.Note{{Code: "QUERY_PARSE_ERROR", Message: "x"}}
	res, err := TranslateMonitor(a)
	if err != nil {
		t.Fatal(err)
	}
	if res.Asset.Grade != ir.GradeManual || len(res.Asset.Notes) != 1 || res.Search != "" {
		t.Errorf("result = %+v, want the reader's grade and note only", res)
	}
}

func TestStatusRangeNegated(t *testing.T) {
	e, err := lang.ParseDatadogSearch("-@http.status_code:4*")
	if err != nil {
		t.Fatal(err)
	}
	if got := TranslateSearch(e).Query; got != "{ (span.http.status_code < 400 || span.http.status_code >= 500) }" {
		t.Errorf("got %s", got)
	}
	e, _ = lang.ParseDatadogSearch("@http.status_code:50*")
	if got := TranslateSearch(e).Query; got != "{ span.http.status_code >= 500 && span.http.status_code < 510 }" {
		t.Errorf("got %s", got)
	}
}

func FuzzTranslateSearch(f *testing.F) {
	for _, s := range []string{"service:web -status:error @duration:>1s", "env:(a OR b) x:1", "-@http.status_code:5*"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		e, err := lang.ParseDatadogSearch(s)
		if err != nil {
			return
		}
		r := TranslateSearch(e)
		if len(r.Blockers) == 0 && (!strings.HasPrefix(r.Query, "{ ") || !strings.HasSuffix(r.Query, " }")) {
			t.Fatalf("%q -> %q", s, r.Query)
		}
	})
}

// A $ value is a literal unless the caller asks for template variables,
// and a variable on a status, a duration or a status code is refused.
func TestTemplateVariablesOnlyWithOption(t *testing.T) {
	e, err := lang.ParseDatadogSearch(`service:$svc`)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := TranslateSearch(e).Query, `{ resource.service.name = "$svc" }`; got != want {
		t.Errorf("without variables: %s, want %s", got, want)
	}
	if got, want := TranslateSearchWith(e, Options{Variables: true}).Query, "{ resource.service.name =~ `${svc:regex}` }"; got != want {
		t.Errorf("with variables: %s, want %s", got, want)
	}
	for _, q := range []string{`status:$st`, `@duration:$d`, `@http.status_code:$c`, `@http.response.status_code:$c`, `-@http.response.status_code:($c OR 500)`} {
		e, err := lang.ParseDatadogSearch(q)
		if err != nil {
			t.Fatal(err)
		}
		s := TranslateSearchWith(e, Options{Variables: true})
		if len(s.Blockers) != 1 || s.Blockers[0].Code != NoteSearchUnsupported || !strings.Contains(s.Blockers[0].Message, "is not a string attribute") {
			t.Errorf("%s: %s, %v; want a blocker", q, s.Query, s.Blockers)
		}
	}
}

func TestTemplateVariableForms(t *testing.T) {
	number := "A regex matches string attributes only: if span.team is a number on your spans, the panel shows nothing."
	for _, c := range []struct {
		search, want string
		// note holds words the TEMPLATE_VARIABLE note must hold, and lacks
		// words it must not.
		note, lacks string
	}{
		{`service:$svc`, "{ resource.service.name =~ `${svc:regex}` }", "Search service:$svc uses a dashboard template variable; it was written as a regex match on ${svc:regex} in a backtick string", "is a number"},
		// A fixed value next to a variable is escaped once.
		{`service:($svc OR web.api)`, "{ resource.service.name =~ `${svc:regex}|web\\.api` }", "service:$svc", "is a number"},
		{`resource_name:$r`, "{ name =~ `${r:regex}` }", "resource_name:$r", "is a number"},
		{`@team:$team`, "{ span.team =~ `${team:regex}` }", number, "negated"},
		{`team:$team`, "{ span.team =~ `${team:regex}` }", number, "negated"},
		{`-env:$env`, "{ resource.deployment.environment !~ `${env:regex}` }", "The match is negated: with All selected it matches nothing.", "is a number"},
	} {
		e, err := lang.ParseDatadogSearch(c.search)
		if err != nil {
			t.Fatal(err)
		}
		s := TranslateSearchWith(e, Options{Variables: true})
		if s.Query != c.want {
			t.Errorf("%s: %s, want %s", c.search, s.Query, c.want)
		}
		var notes []string
		for _, n := range s.Notes {
			if n.Code == "TEMPLATE_VARIABLE" {
				notes = append(notes, n.Message)
			}
		}
		if len(notes) != 1 || !strings.Contains(notes[0], c.note) || strings.Contains(notes[0], c.lacks) || strings.Contains(notes[0], "${name:regex}") {
			t.Errorf("%s: TEMPLATE_VARIABLE notes %q; want one with %q and without %q", c.search, notes, c.note, c.lacks)
		}
	}
	// A fixed value with a backtick cannot share a backtick string.
	e, err := lang.ParseDatadogSearch("service:($svc OR a`b)")
	if err != nil {
		t.Fatal(err)
	}
	if s := TranslateSearchWith(e, Options{Variables: true}); len(s.Blockers) != 1 || s.Blockers[0].Code != NoteSearchUnsupported || s.Query != "" {
		t.Errorf("backtick next to a variable: %+v", s)
	}
}
