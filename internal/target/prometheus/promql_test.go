package prometheus

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/promql/parser"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/lang"
)

func mustParse(t *testing.T, q string) *ir.Expr {
	t.Helper()
	e, err := lang.ParseDatadogQuery(q)
	if err != nil {
		t.Fatalf("ParseDatadogQuery(%q): %v", q, err)
	}
	return e
}

func codes(notes []ir.Note) []string { return noteCodes(notes) }

const (
	unmapped = NoteMetricNameUnmapped
	gauge    = NoteMetricTypeAssumedGauge
	counter  = NoteCounterAssumed
	sub      = NoteTimeAggSubquery
)

func TestTranslate(t *testing.T) {
	tests := []struct {
		name  string
		query string
		want  string
		notes []string
	}{
		{"gauge with tags", "avg:system.cpu.user{env:prod,host:a}", `avg(system_cpu_user{env="prod",host="a"})`, []string{unmapped, gauge}},
		{"no filter", "sum:a{*}", `sum(a)`, []string{unmapped, gauge}},
		{"group by", "max:a{*} by {host,az}", `max by (host, az) (a)`, []string{unmapped, gauge}},
		{"min", "min:a{*}", `min(a)`, []string{unmapped, gauge}},
		{"bare metric", "a{env:prod}", `avg(a{env="prod"})`, []string{NoteDefaultSpaceAggAvg, unmapped, gauge}},
		{"label sanitised", "sum:a{dc.name:x} by {k8s-pod}", `sum by (k8s_pod) (a{dc_name="x"})`, []string{NoteLabelNameSanitised, unmapped, gauge}},
		{"as_rate", "sum:req{*}.as_rate()", `sum(rate(req[1m]))`, []string{counter, unmapped}},
		{"as_count", "sum:req{*}.as_count()", `sum(increase(req[1m]))`, []string{counter, unmapped}},
		{"per_second", "per_second(sum:req{*})", `sum(rate(req[1m]))`, []string{counter, unmapped}},
		{"per_minute", "per_minute(sum:req{*})", `sum(rate(req[1m])) * 60`, []string{counter, unmapped}},
		{"per_hour", "per_hour(sum:req{*})", `sum(rate(req[1m])) * 3600`, []string{counter, unmapped}},
		{"diff", "diff(avg:temp{*})", `avg(delta(temp[1m]))`, []string{NoteDiffAsDelta, unmapped}},
		{"rollup gauge", "avg:a{*}.rollup(max, 300)", `avg(max_over_time(a[5m]))`, []string{unmapped, NoteRollupAlignment}},
		{"rollup count", "sum:a{*}.rollup(count)", `sum(count_over_time(a[1m]))`, []string{unmapped, NoteRollupAlignment}},
		{"as_count rollup sum", "sum:a{*}.as_count().rollup(sum, 60)", `sum(increase(a[1m]))`, []string{counter, unmapped, NoteRollupAlignment}},
		{"as_rate rollup avg", "sum:a{*}.as_rate().rollup(avg, 120)", `sum(rate(a[2m]))`, []string{counter, unmapped, NoteRollupAlignment}},
		{"fill", "sum:a{*}.fill(zero)", `sum(a)`, []string{NoteFillDropped, unmapped, gauge}},
		{"abs", "abs(sum:a{*})", `abs(sum(a))`, []string{unmapped, gauge}},
		{"clamp_min", "clamp_min(sum:a{*}, 0)", `clamp_min(sum(a), 0)`, []string{unmapped, gauge}},
		{"clamp_max", "clamp_max(sum:a{*}, 1.5)", `clamp_max(sum(a), 1.5)`, []string{unmapped, gauge}},
		{"hour_before", "hour_before(sum:a{*})", `sum(a offset 1h)`, []string{unmapped, gauge}},
		{"day_before", "day_before(sum:a{*})", `sum(a offset 1d)`, []string{unmapped, gauge}},
		{"week_before", "week_before(sum:a{*})", `sum(a offset 1w)`, []string{unmapped, gauge}},
		{"timeshift", "timeshift(sum:a{*}, -90)", `sum(a offset 1m30s)`, []string{unmapped, gauge}},
		{"offset with counter", "hour_before(sum:a{*}.as_count())", `sum(increase(a[1m] offset 1h))`, []string{counter, unmapped}},
		{"arithmetic", "sum:a{*} + sum:b{*} * 2", `sum(a) + sum(b) * 2`, []string{unmapped, gauge}},
		{"brackets kept left", "(sum:a{*} - sum:b{*}) / sum:c{*}", `(sum(a) - sum(b)) / sum(c)`, []string{unmapped, gauge}},
		{"brackets kept right", "sum:a{*} - (sum:b{*} - sum:c{*})", `sum(a) - (sum(b) - sum(c))`, []string{unmapped, gauge}},
		{"brackets not added", "sum:a{*} * 2 + 1", `sum(a) * 2 + 1`, []string{unmapped, gauge}},
		{"matching groups", "sum:a{*} by {host} / sum:b{*} by {host}", `sum by (host) (a) / sum by (host) (b)`, []string{unmapped, gauge}},
		{"time aggregate", "avg(last_5m):sum:a{*}", `avg_over_time((sum(a))[5m:1m])`, []string{unmapped, gauge, sub}},
		{"last", "last(last_1h):sum:a{*}", `last_over_time((sum(a))[1h:1m])`, []string{unmapped, gauge, sub}},
		{"threshold", "max(last_15m):sum:a{*} by {host} >= -2.5", `max_over_time((sum by (host) (a))[15m:1m]) >= -2.5`, []string{unmapped, gauge, sub}},
		{"comparison ops", "min(last_1d):sum:a{*} != 0", `min_over_time((sum(a))[1d:1m]) != 0`, []string{unmapped, gauge, sub}},
		{"window weeks", "sum(last_1w):sum:a{*} < 1", `sum_over_time((sum(a))[1w:1m]) < 1`, []string{unmapped, gauge, sub}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, notes, g, err := Translate(mustParse(t, tt.query), Options{SampleInterval: 15 * time.Second})
			if err != nil {
				t.Fatalf("Translate(%q): %v", tt.query, err)
			}
			if got != tt.want || g != ir.GradeApproximate || !reflect.DeepEqual(codes(notes), tt.notes) {
				t.Errorf("Translate(%q)\n got: %s [%s] %v\nwant: %s [approximate] %v", tt.query, got, g, codes(notes), tt.want, tt.notes)
			}
			if _, err := promParser.ParseExpr(got); err != nil {
				t.Errorf("output does not parse: %v", err)
			}
		})
	}
}

func TestTranslateManual(t *testing.T) {
	tests := []struct {
		name, query, note string
	}{
		{"percentile", "p95:lat{*}", NoteUnsupportedFunction},
		{"unknown function", "anomalies(avg:a{*}, 'basic', 2)", NoteUnsupportedFunction},
		{"top", "top(avg:a{*} by {host}, 10, 'mean', 'desc')", NoteUnsupportedFunction},
		{"month_before", "month_before(sum:a{*})", NoteUnsupportedFunction},
		{"rollup unknown agg", "sum:a{*}.rollup(median)", NoteUnsupportedFunction},
		{"group mismatch", "sum:a{*} by {host} / sum:b{*}", NoteVectorMatchUnclear},
		{"counter around arithmetic", "(sum:a{*} + sum:b{*}).as_count()", NoteUnsupportedCombination},
		{"counter around abs", "abs(sum:a{*}).as_rate()", NoteUnsupportedCombination},
		{"two counters", "per_second(sum:a{*}.as_count())", NoteUnsupportedCombination},
		{"two rollups", "sum:a{*}.rollup(sum).rollup(avg)", NoteUnsupportedCombination},
		{"count with avg rollup", "sum:a{*}.as_count().rollup(avg)", NoteUnsupportedCombination},
		{"diff with rollup", "diff(sum:a{*}.rollup(avg))", NoteUnsupportedCombination},
		{"per_minute inside counter", "per_minute(sum:a{*}).as_count()", NoteUnsupportedCombination},
		{"future timeshift", "timeshift(sum:a{*}, 60)", NoteUnsupportedCombination},
		{"fractional timeshift", "timeshift(sum:a{*}, -1.5)", NoteUnsupportedCombination},
		{"abs of constant", "abs(2)", NoteUnsupportedCombination},
		{"constant on the left", "avg(last_5m):1 > 0", NoteUnsupportedCombination},
		{"time agg of constant", "avg(last_5m):2", NoteUnsupportedCombination},
		{"clamp without number", "clamp_min(sum:a{*}, sum:b{*})", NoteUnsupportedCombination},
		{"label collision", "sum:a{a.b:x,a_b:y}", NoteUnsupportedCombination},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, notes, g, err := Translate(mustParse(t, tt.query), Options{SampleInterval: 15 * time.Second})
			if err != nil {
				t.Fatalf("Translate(%q): %v", tt.query, err)
			}
			if got != "" || g != ir.GradeManual || !reflect.DeepEqual(codes(notes), []string{tt.note}) {
				t.Errorf("Translate(%q) = %q [%s] %v, want \"\" [manual] [%s]", tt.query, got, g, codes(notes), tt.note)
			}
		})
	}
}

// Trees the Datadog parser does not produce, to cover the writer's guards.
func TestTranslateHandBuiltTrees(t *testing.T) {
	metric := ir.Expr{Kind: ir.ExprMetric, Name: "a"}
	tests := []struct {
		name    string
		expr    ir.Expr
		wantErr string // writer bug: returned as an error
		note    string // otherwise: manual with this note
	}{
		{"string node", ir.Expr{Kind: ir.ExprString, Value: "x"}, "", NoteUnsupportedCombination},
		{"time aggregate unknown", ir.Expr{Kind: ir.ExprAggregate, Name: "median", Labels: map[string]string{"window": "last_5m"}, Args: []ir.Expr{metric}}, "", NoteUnsupportedFunction},
		{"bad window", ir.Expr{Kind: ir.ExprAggregate, Name: "avg", Labels: map[string]string{"window": "last_5y"}, Args: []ir.Expr{metric}}, "bad window", ""},
		{"aggregate without metric", ir.Expr{Kind: ir.ExprAggregate, Name: "sum"}, "without a metric", ""},
		{"function without args", ir.Expr{Kind: ir.ExprFunc, Name: "abs"}, "without arguments", ""},
		{"unknown operator", ir.Expr{Kind: ir.ExprBinary, Name: "%", Args: []ir.Expr{metric, metric}}, "unknown binary operator", ""},
		{"bad number", ir.Expr{Kind: ir.ExprNumber, Value: "x"}, "bad number", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, notes, g, err := Translate(&tt.expr, Options{})
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || g != ir.GradeManual || !reflect.DeepEqual(codes(notes), []string{tt.note}) {
				t.Errorf("got [%s] %v err=%v, want [manual] [%s]", g, codes(notes), err, tt.note)
			}
		})
	}
	if _, _, _, err := Translate(nil, Options{}); err == nil {
		t.Error("Translate(nil) must fail")
	}
}

type fixedMapper map[string]string

func (m fixedMapper) MapMetric(n string) (string, bool) {
	p, ok := m[n]
	return p, ok
}

func TestTranslateOptions(t *testing.T) {
	opts := Options{Names: fixedMapper{"system.cpu.user": "node_cpu_user_ratio"}, Step: 30 * time.Second, SampleInterval: 5 * time.Second}
	got, notes, _, err := Translate(mustParse(t, "avg(last_5m):sum:system.cpu.user{*}.as_rate() > 1"), opts)
	if err != nil {
		t.Fatal(err)
	}
	want := `avg_over_time((sum(rate(node_cpu_user_ratio[30s])))[5m:30s]) > 1`
	if got != want || !reflect.DeepEqual(codes(notes), []string{counter, sub}) {
		t.Errorf("got %s %v, want %s [%s %s]", got, codes(notes), want, counter, sub)
	}
}

// The upstream printer drops brackets; finish must catch a tree that prints
// to text meaning something else.
func TestFinishCatchesLostBrackets(t *testing.T) {
	a := &parser.NumberLiteral{Val: 1}
	inner := &parser.BinaryExpr{Op: parser.SUB, LHS: a, RHS: a}
	bad := &parser.BinaryExpr{Op: parser.DIV, LHS: inner, RHS: a} // prints "1 - 1 / 1"
	if _, err := finish(bad); err == nil || !strings.Contains(err.Error(), "different tree") {
		t.Errorf("finish(unbracketed) err = %v, want a different-tree error", err)
	}
	if got, err := finish(binaryExpr(parser.DIV, inner, a, false)); err != nil || got != "(1 - 1) / 1" {
		t.Errorf("finish(bracketed) = %q, %v", got, err)
	}
}

func TestSanitise(t *testing.T) {
	for in, want := range map[string]string{
		"system.cpu.user": "system_cpu_user", "a-b:c": "a_b:c", "9lives": "_9lives", "ok_1": "ok_1",
	} {
		if got := sanitise(in, true); got != want {
			t.Errorf("sanitise(%q, metric) = %q, want %q", in, got, want)
		}
	}
	if got := sanitise("a:b", false); got != "a_b" {
		t.Errorf("label names may not keep ':', got %q", got)
	}
}

// Counter and difference reads cover at least four sample intervals
// (docs/design/counter-range.md), converted back to Datadog's per-step
// value when the range is wider than the step.
func TestCounterRangeWidened(t *testing.T) {
	cases := []struct {
		query    string
		interval time.Duration
		want     string
	}{
		{"sum:req{*}.as_count()", 15 * time.Second, "sum(increase(req[1m]))"},
		{"sum:req{*}.as_count()", time.Minute, "sum(rate(req[4m]) * 60)"},
		{"sum:req{*}.as_rate()", time.Minute, "sum(rate(req[4m]))"},
		{"diff(sum:req{*})", time.Minute, "sum(delta(req[4m]) / 4)"},
		{"diff(sum:req{*})", 30 * time.Second, "sum(delta(req[2m]) / 2)"},
		// An explicit rollup interval of 5m already covers four samples.
		{"sum:req{*}.as_count().rollup(sum, 300)", time.Minute, "sum(increase(req[5m]))"},
		// A 2m rollup at one sample a minute is widened to 4m, per 2m.
		{"sum:req{*}.as_count().rollup(sum, 120)", time.Minute, "sum(rate(req[4m]) * 120)"},
		// Gauge rollups need one sample: not widened.
		{"avg:temp{*}.rollup(max, 60)", time.Minute, "avg(max_over_time(temp[1m]))"},
	}
	for _, c := range cases {
		got, notes, _, err := Translate(mustParse(t, c.query), Options{SampleInterval: c.interval})
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s at %s: got %s, want %s", c.query, c.interval, got, c.want)
		}
		widened := false
		for _, n := range notes {
			widened = widened || n.Code == NoteCounterRangeWidened
		}
		if wantWide := strings.Contains(c.want, "[4m]") || strings.Contains(c.want, "[2m]"); widened != wantWide {
			t.Errorf("%s at %s: COUNTER_RANGE_WIDENED = %v", c.query, c.interval, widened)
		}
	}
}

// Found by fuzzing: a wildcard tag value that is not valid UTF-8 gives a
// regex Prometheus refuses. It must grade manual with a note, not panic.
func TestInvalidMatcherValueIsManual(t *testing.T) {
	e := mustParse(t, "avg00{0:0*0000000\x810}")
	got, notes, g, err := Translate(e, Options{})
	if err != nil {
		t.Fatalf("Translate: %v", err)
	}
	if g != ir.GradeManual || got != "" {
		t.Fatalf("got %q graded %s, want manual and no query", got, g)
	}
	found := false
	for _, n := range notes {
		found = found || n.Code == NoteUnsupportedCombination
	}
	if !found {
		t.Errorf("notes %v lack %s", codes(notes), NoteUnsupportedCombination)
	}
}
