package lang

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestParseDatadogSearch(t *testing.T) {
	term := func(key, op string, vals ...string) SearchTerm { return SearchTerm{Key: key, Op: op, Values: vals} }
	tests := []struct {
		in   string
		want SearchExpr
	}{
		{"", nil},
		{"  * ", nil},
		{"service:web", term("service", ":", "web")},
		{"service:web env:prod", SearchAnd{Parts: []SearchExpr{term("service", ":", "web"), term("env", ":", "prod")}}},
		{"service:web AND env:prod", SearchAnd{Parts: []SearchExpr{term("service", ":", "web"), term("env", ":", "prod")}}},
		{"service:(web OR api)", term("service", ":", "web", "api")},
		{"service:(web api)", term("service", ":", "web", "api")},
		{"-env:dev", SearchNot{X: term("env", ":", "dev")}},
		{"NOT env:dev", SearchNot{X: term("env", ":", "dev")}},
		{"@http.status_code:>=500", term("@http.status_code", ">=", "500")},
		{"@duration:<1s", term("@duration", "<", "1s")},
		{"@duration:[100 TO 200]", term("@duration", "range", "100", "200")},
		{`"connection refused"`, SearchTerm{Op: ":", Values: []string{"connection refused"}, Quoted: true}},
		{`resource_name:"GET /api/cart"`, term("resource_name", ":", "GET /api/cart")},
		{`timeout`, term("", ":", "timeout")},
		{`web\:1`, term("", ":", "web:1")},
		{"service:web OR status:error", SearchOr{Parts: []SearchExpr{term("service", ":", "web"), term("status", ":", "error")}}},
		{"service:web (env:prod OR env:staging)", SearchAnd{Parts: []SearchExpr{
			term("service", ":", "web"),
			SearchOr{Parts: []SearchExpr{term("env", ":", "prod"), term("env", ":", "staging")}},
		}}},
	}
	for _, tt := range tests {
		got, err := ParseDatadogSearch(tt.in)
		if err != nil {
			t.Errorf("%q: %v", tt.in, err)
			continue
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%q:\n got %#v\nwant %#v", tt.in, got, tt.want)
		}
	}
}

func TestParseDatadogSearchErrors(t *testing.T) {
	for _, in := range []string{
		"service:(web",
		"service:()",
		"service:",
		`"unterminated`,
		"(service:web",
		"service:web)",
		"@duration:[100 200]",
		"@duration:>",
		"service:web OR",
	} {
		if _, err := ParseDatadogSearch(in); err == nil {
			t.Errorf("%q parsed, want an error", in)
		}
	}
}

func TestParseDatadogEventMonitor(t *testing.T) {
	m, err := ParseDatadogEventMonitor(`logs("service:web status:error").index("main","audit").rollup("avg", "@duration").by("service,@http.method").last("15m") >= 2.5`)
	if err != nil {
		t.Fatal(err)
	}
	want := &EventMonitor{
		Source: SourceLogs, Search: "service:web status:error",
		Query: SearchAnd{Parts: []SearchExpr{
			SearchTerm{Key: "service", Op: ":", Values: []string{"web"}},
			SearchTerm{Key: "status", Op: ":", Values: []string{"error"}},
		}},
		Indexes: []string{"main", "audit"}, Rollup: "avg", Measure: "@duration",
		By: []string{"service", "@http.method"}, Window: "15m", Comparator: ">=", Threshold: "2.5",
	}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("got %#v\nwant %#v", m, want)
	}

	m, err = ParseDatadogEventMonitor(`trace-analytics("service:ad @duration:>2s").last("5m") > 20`)
	if err != nil {
		t.Fatal(err)
	}
	if m.Source != SourceTraceAnalytics || m.Rollup != "count" || m.Threshold != "20" {
		t.Errorf("got %#v; want trace-analytics, default rollup count, threshold 20", m)
	}
}

func TestParseDatadogEventMonitorErrors(t *testing.T) {
	notEvent := []string{
		"avg(last_5m):avg:system.cpu.user{*} > 1",
		`rum("@type:view").rollup("count").last("5m") > 1`,
		"",
	}
	for _, in := range notEvent {
		if _, err := ParseDatadogEventMonitor(in); !errors.Is(err, ErrNotEventMonitor) {
			t.Errorf("%q: err = %v, want ErrNotEventMonitor", in, err)
		}
	}
	bad := map[string]string{
		`logs("service:(web").last("5m") > 1`:                    "search",
		`logs("a", "b").last("5m") > 1`:                          "one search string",
		`logs("a").rollup("count").last("5m")`:                   "", // no threshold is not a syntax error
		`logs("a").rollup("count") > 1`:                          "no .last() window",
		`logs("a").last("5 minutes") > 1`:                        "not a duration",
		`logs("a").frobnicate("x").last("5m") > 1`:               "unknown monitor method",
		`logs("a").last("5m") > `:                                "expected a threshold",
		`logs("a").last("5m") > 1 extra`:                         "unexpected",
		`logs("a").rollup("avg", "@d", "x").last("5m") > 1`:      "rollup",
		`logs(service:web).last("5m") > 1`:                       "quoted argument",
		`trace-analytics("service:web").last("5m", "1h") > 1`:    "one window",
		`logs("unterminated).last("5m") > 1`:                     "",
		`logs("a").index("*").by("service").last("1h") < 1 && x`: "unexpected",
	}
	for in, want := range bad {
		_, err := ParseDatadogEventMonitor(in)
		if want == "" {
			continue // only checked not to panic
		}
		if err == nil || errors.Is(err, ErrNotEventMonitor) || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want a syntax error containing %q", in, err, want)
		}
	}
}

func FuzzParseDatadogSearch(f *testing.F) {
	for _, s := range []string{
		"service:web env:prod status:error @http.status_code:>=500 -@usr.id:123 \"timeout\"",
		"service:(web OR api) -env:dev", "@duration:[100 TO 200] time*", "NOT (a OR b)", `x\:y`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = ParseDatadogSearch(s)
		_, _ = ParseDatadogEventMonitor(`logs("` + strings.ReplaceAll(s, `"`, `\"`) + `").last("5m") > 1`)
	})
}

func TestParseDatadogEventQuery(t *testing.T) {
	m, err := ParseDatadogEventQuery(`logs("status:error").index("*").rollup("pc95","@duration").by("service","@http.method")`)
	if err != nil {
		t.Fatal(err)
	}
	if m.Source != SourceLogs || m.Rollup != "pc95" || m.Measure != "@duration" || len(m.By) != 2 || m.Window != "" || m.Comparator != "" {
		t.Errorf("parsed %+v", m)
	}
	m, err = ParseDatadogEventQuery(`trace-analytics("")`)
	if err != nil || m.Query != nil || m.Rollup != "count" {
		t.Errorf("empty search: %+v, %v", m, err)
	}
	for _, bad := range []string{
		`logs("x").rollup("count") > 5`, // a widget query has no threshold
		`logs("x").last("five")`,
		`metrics("x")`,
	} {
		if _, err := ParseDatadogEventQuery(bad); err == nil {
			t.Errorf("%s: parsed", bad)
		}
	}
	// A monitor still needs its window.
	if _, err := ParseDatadogEventMonitor(`logs("x").rollup("count") > 5`); err == nil {
		t.Error("monitor without .last() parsed")
	}
}

// ScanDatadogSearch says what each word and phrase is, with the text it
// covers, so a rewrite can leave a phrase, a range or part of a word alone.
func TestScanDatadogSearch(t *testing.T) {
	type tok struct {
		kind SearchTokenKind
		key  string
		text string
	}
	tests := []struct {
		in   string
		want []tok
	}{
		{"", nil},
		{" * ", nil},
		{`$env status:error`, []tok{{SearchWord, "", "$env"}, {SearchKey, "", "status"}, {SearchValue, "status", "error"}}},
		{`-$env NOT $svc`, []tok{{SearchWord, "", "$env"}, {SearchWord, "", "$svc"}}},
		{`"deploy $env now" x`, []tok{{SearchPhrase, "", `"deploy $env now"`}, {SearchWord, "", "x"}}},
		{`env:($env.value OR "a b" prod)`, []tok{
			{SearchKey, "", "env"}, {SearchGroupValue, "env", "$env.value"},
			{SearchQuotedValue, "env", `"a b"`}, {SearchGroupValue, "env", "prod"},
		}},
		{`env:"$env"`, []tok{{SearchKey, "", "env"}, {SearchQuotedValue, "env", `"$env"`}}},
		{`@d:[$lo TO 9]`, []tok{{SearchKey, "", "@d"}, {SearchRangeBound, "@d", "$lo"}, {SearchRangeBound, "@d", "9"}}},
		{`@d:>=$min`, []tok{{SearchKey, "", "@d"}, {SearchComparisonValue, "@d", "$min"}}},
		{`service:web-$env ($svc OR service:web)`, []tok{
			{SearchKey, "", "service"}, {SearchValue, "service", "web-$env"},
			{SearchWord, "", "$svc"}, {SearchKey, "", "service"}, {SearchValue, "service", "web"},
		}},
	}
	for _, tt := range tests {
		toks, err := ScanDatadogSearch(tt.in)
		if err != nil {
			t.Errorf("%q: %v", tt.in, err)
			continue
		}
		var got []tok
		for _, k := range toks {
			got = append(got, tok{k.Kind, k.Key, tt.in[k.Start:k.End]})
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%q:\n got %v\nwant %v", tt.in, got, tt.want)
		}
	}
	// It refuses what ParseDatadogSearch refuses.
	for _, in := range []string{"service:(web", `"unterminated`, "service:web)"} {
		if _, err := ScanDatadogSearch(in); err == nil {
			t.Errorf("%q scanned, want an error", in)
		}
	}
}
