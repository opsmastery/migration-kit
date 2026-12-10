package lang

import (
	"reflect"
	"strings"
	"testing"

	"github.com/opsmastery/migration-kit/internal/ir"
)

func metric(name string, labels map[string]string) ir.Expr {
	return ir.Expr{Kind: ir.ExprMetric, Name: name, Labels: labels}
}

func agg(name string, args ...ir.Expr) ir.Expr {
	return ir.Expr{Kind: ir.ExprAggregate, Name: name, Args: args}
}

func fn(name string, args ...ir.Expr) ir.Expr {
	return ir.Expr{Kind: ir.ExprFunc, Name: name, Args: args}
}

func bin(op string, l, r ir.Expr) ir.Expr {
	return ir.Expr{Kind: ir.ExprBinary, Name: op, Args: []ir.Expr{l, r}}
}

func num(v string) ir.Expr { return ir.Expr{Kind: ir.ExprNumber, Value: v} }
func str(v string) ir.Expr { return ir.Expr{Kind: ir.ExprString, Value: v} }
func kw(name string, v ir.Expr) ir.Expr {
	return ir.Expr{Kind: ir.ExprKeyword, Name: name, Args: []ir.Expr{v}}
}

func window(aggName, w string, arg ir.Expr) ir.Expr {
	return ir.Expr{Kind: ir.ExprAggregate, Name: aggName, Labels: map[string]string{"window": w}, Args: []ir.Expr{arg}}
}

func TestParseDatadogQuery(t *testing.T) {
	cpu := metric("system.cpu.user", map[string]string{"host": "host1"})
	tests := []struct {
		name  string
		query string
		want  ir.Expr
	}{
		{"bare metric", "system.cpu.user{host:host1}", cpu},
		{"no filter", "sum:system.cpu.user{*}", agg("sum", metric("system.cpu.user", nil))},
		{"space aggregator", "sum:system.cpu.user{host:host1}", agg("sum", cpu)},
		{"percentile aggregator", "p95:trace.http.request{*}", agg("p95", metric("trace.http.request", nil))},
		{
			"multiple tags",
			"avg:system.cpu.user{host:host1, env:prod,region:us-west-2}",
			agg("avg", metric("system.cpu.user", map[string]string{"host": "host1", "env": "prod", "region": "us-west-2"})),
		},
		{
			"group by",
			"sum:system.cpu.user{env:prod} by {host,az}",
			agg("sum", metric("system.cpu.user", map[string]string{"env": "prod"}), str("host"), str("az")),
		},
		{
			"monitor with threshold",
			"avg(last_1h):sum:system.cpu.user{host:host1} > 80",
			bin(">", window("avg", "last_1h", agg("sum", cpu)), num("80")),
		},
		{
			"threshold without spaces",
			"max(last_5m):sum:a.b{*}>=5.5",
			bin(">=", window("max", "last_5m", agg("sum", metric("a.b", nil))), num("5.5")),
		},
		{
			"negative threshold",
			"min(last_15m):avg:a{*} < -1",
			bin("<", window("min", "last_15m", agg("avg", metric("a", nil))), num("-1")),
		},
		{
			"monitor with group by",
			"avg(last_5m):avg:system.cpu.user{env:prod} by {host} > 80",
			bin(">", window("avg", "last_5m", agg("avg", metric("system.cpu.user", map[string]string{"env": "prod"}), str("host"))), num("80")),
		},
		{
			"methods",
			"sum:http.requests{*}.as_count().rollup(sum, 60)",
			fn("rollup", fn("as_count", agg("sum", metric("http.requests", nil))), str("sum"), num("60")),
		},
		{
			"function",
			"abs(sum:a{*})",
			fn("abs", agg("sum", metric("a", nil))),
		},
		{
			"function with string args",
			"top(avg:a{*} by {host}, 10, 'mean', 'desc')",
			fn("top", agg("avg", metric("a", nil), str("host")), num("10"), str("mean"), str("desc")),
		},
		{
			"negated tags",
			"avg:a{env:prod,!host:h1,-host:h2}",
			agg("avg", ir.Expr{Kind: ir.ExprMetric, Name: "a", Labels: map[string]string{"env": "prod"}, Exclude: map[string][]string{"host": {"h1", "h2"}}}),
		},
		{
			"only negated tags",
			"avg:a{!env:dev}",
			agg("avg", ir.Expr{Kind: ir.ExprMetric, Name: "a", Exclude: map[string][]string{"env": {"dev"}}}),
		},
		{"wildcard value", "avg:a{host:web-*}", agg("avg", metric("a", map[string]string{"host": "web-*"}))},
		{
			"keyword arguments and a forecast window",
			"max(next_1w):forecast(avg:a{*}, 'linear', 1, interval='60m', history=7, model=default) >= 3",
			bin(">=", window("max", "next_1w", fn("forecast", agg("avg", metric("a", nil)), str("linear"), num("1"),
				kw("interval", str("60m")), kw("history", num("7")), kw("model", str("default")))), num("3")),
		},
		{
			"arithmetic precedence",
			"sum:a{*} + sum:b{*} * 2",
			bin("+", agg("sum", metric("a", nil)), bin("*", agg("sum", metric("b", nil)), num("2"))),
		},
		{
			"parentheses",
			"(sum:a{*} - sum:b{*}) / sum:c{*} * 100",
			bin("*", bin("/", bin("-", agg("sum", metric("a", nil)), agg("sum", metric("b", nil))), agg("sum", metric("c", nil))), num("100")),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseDatadogQuery(tt.query)
			if err != nil {
				t.Fatalf("ParseDatadogQuery(%q) error: %v", tt.query, err)
			}
			if !reflect.DeepEqual(*got, tt.want) {
				t.Errorf("ParseDatadogQuery(%q)\n got: %+v\nwant: %+v", tt.query, *got, tt.want)
			}
		})
	}
}

func TestParseDatadogQueryErrors(t *testing.T) {
	tests := []struct {
		name, query, wantErr string
	}{
		{"empty", "  ", "empty query"},
		{"not datadog syntax", "avg:sum:system.cpu.user{host:host1}", "expected '{' after metric"},
		{"window without parens", "last_1h:sum:a{*}", "unsupported aggregator"},
		{"unknown function", "frobnicate(sum:a{*})", "unsupported function"},
		{"unknown aggregator", "median:a{*}", "unsupported aggregator"},
		{"unknown method", "sum:a{*}.as_magic()", "unsupported method"},
		{"missing tags", "sum:system.cpu.user", "expected '{'"},
		{"empty tags", "sum:a{}", "empty tag filter"},
		{"key wildcard", "sum:a{ho*:web}", "wildcards"},
		{"presence filter", "sum:a{host:*}", "tag-presence"},
		{"required and excluded", "sum:a{env:prod,!env:dev}", "both required and excluded"},
		{"repeated exclusion", "sum:a{!env:dev,!env:dev}", "more than once"},
		{"keyword without value", "forecast(avg:a{*}, 'linear', 1, interval=)", "keyword interval"},
		{"boolean tags", "sum:a{env:prod AND host:a}", "boolean"},
		{"bare tag", "sum:a{production}", "only key:value"},
		{"duplicate key", "sum:a{host:a,host:b}", "more than once"},
		{"by without aggregator", "a{*} by {host}", "needs a space aggregator"},
		{"unclosed brace", "sum:a{host:a", "unclosed '{'"},
		{"stray brace", "sum:a{*}}", "unexpected '}'"},
		{"trailing input", "sum:a{*} sum:b{*}", "unexpected \"sum\""},
		{"missing threshold", "avg(last_5m):sum:a{*} >", "threshold"},
		{"non-numeric threshold", "avg(last_5m):sum:a{*} > high", "threshold"},
		{"bad window", "avg(last_hour):sum:a{*} > 1", "unsupported function \"avg\""},
		{"unclosed paren", "abs(sum:a{*}", "expected"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseDatadogQuery(tt.query)
			if err == nil {
				t.Fatalf("ParseDatadogQuery(%q) = %+v, want error containing %q", tt.query, got, tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("ParseDatadogQuery(%q) error = %q, want it to contain %q", tt.query, err, tt.wantErr)
			}
		})
	}
}

func TestIsWindow(t *testing.T) {
	for s, want := range map[string]bool{
		"last_5m": true, "last_15m": true, "last_4h": true, "last_2d": true, "last_1w": true, "last_30s": true,
		"next_1w": true, "next_3d": true,
		"last_": false, "last_h": false, "last_5y": false, "5m": false, "last_1.5h": false, "next_": false,
	} {
		if got := isWindow(s); got != want {
			t.Errorf("isWindow(%q) = %v, want %v", s, got, want)
		}
	}
}
