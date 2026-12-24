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
// and a variable on a status or duration is refused.
func TestTemplateVariablesOnlyWithOption(t *testing.T) {
	e, err := lang.ParseDatadogSearch(`service:$svc`)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := TranslateSearch(e).Query, `{ resource.service.name = "$svc" }`; got != want {
		t.Errorf("without variables: %s, want %s", got, want)
	}
	if got, want := TranslateSearchWith(e, Options{Variables: true}).Query, `{ resource.service.name =~ "${svc:regex}" }`; got != want {
		t.Errorf("with variables: %s, want %s", got, want)
	}
	for _, q := range []string{`status:$st`, `@duration:$d`, `@http.status_code:$c`} {
		e, err := lang.ParseDatadogSearch(q)
		if err != nil {
			t.Fatal(err)
		}
		if s := TranslateSearchWith(e, Options{Variables: true}); len(s.Blockers) == 0 {
			t.Errorf("%s: %s, want a blocker", q, s.Query)
		}
	}
}
