package prometheus

import (
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
)

// functionCase pins the translation of one entry of the writer's mapping
// tables. Expected expressions are written by hand from
// docs/design/promql-writer.md, not copied from the writer's output.
type functionCase struct {
	query string
	want  string // empty for manual
	grade ir.Grade
	notes []string
}

// Methods handled by the switch in (*translator).function. Keep this in step
// with that switch; each one needs a case in functionCases.
var methodFuncs = []string{
	"as_rate", "per_second", "as_count", "diff", "rollup", "fill",
	"per_minute", "per_hour", "abs", "clamp_min", "clamp_max", "timeshift",
}

// functionCases has one entry per mapping, keyed "<table>:<name>".
var functionCases = map[string]functionCase{
	// Space aggregators.
	"space:avg": {"avg:a{*}", `avg(a)`, ir.GradeApproximate, []string{unmapped, gauge}},
	"space:sum": {"sum:a{*}", `sum(a)`, ir.GradeApproximate, []string{unmapped, gauge}},
	"space:min": {"min:a{*}", `min(a)`, ir.GradeApproximate, []string{unmapped, gauge}},
	"space:max": {"max:a{*}", `max(a)`, ir.GradeApproximate, []string{unmapped, gauge}},

	// Monitor time aggregators: a subquery over the window.
	"time:avg":  {"avg(last_5m):sum:a{*}", `avg_over_time((sum(a))[5m:1m])`, ir.GradeApproximate, []string{unmapped, gauge, sub}},
	"time:sum":  {"sum(last_5m):sum:a{*}", `sum_over_time((sum(a))[5m:1m])`, ir.GradeApproximate, []string{unmapped, gauge, sub}},
	"time:min":  {"min(last_5m):sum:a{*}", `min_over_time((sum(a))[5m:1m])`, ir.GradeApproximate, []string{unmapped, gauge, sub}},
	"time:max":  {"max(last_5m):sum:a{*}", `max_over_time((sum(a))[5m:1m])`, ir.GradeApproximate, []string{unmapped, gauge, sub}},
	"time:last": {"last(last_5m):sum:a{*}", `last_over_time((sum(a))[5m:1m])`, ir.GradeApproximate, []string{unmapped, gauge, sub}},

	// rollup(agg, seconds) on a gauge: <agg>_over_time on the selector.
	"rollup:avg":   {"sum:a{*}.rollup(avg, 120)", `sum(avg_over_time(a[2m]))`, ir.GradeApproximate, []string{unmapped, NoteRollupAlignment}},
	"rollup:sum":   {"sum:a{*}.rollup(sum, 120)", `sum(sum_over_time(a[2m]))`, ir.GradeApproximate, []string{unmapped, NoteRollupAlignment}},
	"rollup:min":   {"sum:a{*}.rollup(min, 120)", `sum(min_over_time(a[2m]))`, ir.GradeApproximate, []string{unmapped, NoteRollupAlignment}},
	"rollup:max":   {"sum:a{*}.rollup(max, 120)", `sum(max_over_time(a[2m]))`, ir.GradeApproximate, []string{unmapped, NoteRollupAlignment}},
	"rollup:count": {"sum:a{*}.rollup(count, 120)", `sum(count_over_time(a[2m]))`, ir.GradeApproximate, []string{unmapped, NoteRollupAlignment}},

	// Arithmetic and comparison operators keep their PromQL equivalent.
	"op:+":  {"sum:a{*} + sum:b{*}", `sum(a) + sum(b)`, ir.GradeApproximate, []string{unmapped, gauge}},
	"op:-":  {"sum:a{*} - sum:b{*}", `sum(a) - sum(b)`, ir.GradeApproximate, []string{unmapped, gauge}},
	"op:*":  {"sum:a{*} * 2", `sum(a) * 2`, ir.GradeApproximate, []string{unmapped, gauge}},
	"op:/":  {"sum:a{*} / sum:b{*}", `sum(a) / sum(b)`, ir.GradeApproximate, []string{unmapped, gauge}},
	"op:>":  {"sum:a{*} > 1", `sum(a) > 1`, ir.GradeApproximate, []string{unmapped, gauge}},
	"op:>=": {"sum:a{*} >= 1", `sum(a) >= 1`, ir.GradeApproximate, []string{unmapped, gauge}},
	"op:<":  {"sum:a{*} < 1", `sum(a) < 1`, ir.GradeApproximate, []string{unmapped, gauge}},
	"op:<=": {"sum:a{*} <= 1", `sum(a) <= 1`, ir.GradeApproximate, []string{unmapped, gauge}},
	"op:==": {"sum:a{*} == 1", `sum(a) == 1`, ir.GradeApproximate, []string{unmapped, gauge}},
	"op:!=": {"sum:a{*} != 1", `sum(a) != 1`, ir.GradeApproximate, []string{unmapped, gauge}},

	// Offset functions.
	"offset:hour_before": {"hour_before(sum:a{*})", `sum(a offset 1h)`, ir.GradeApproximate, []string{unmapped, gauge}},
	"offset:day_before":  {"day_before(sum:a{*})", `sum(a offset 1d)`, ir.GradeApproximate, []string{unmapped, gauge}},
	"offset:week_before": {"week_before(sum:a{*})", `sum(a offset 1w)`, ir.GradeApproximate, []string{unmapped, gauge}},

	// Methods and functions in the switch.
	"method:as_rate":    {"sum:a{*}.as_rate()", `sum(rate(a[1m]))`, ir.GradeApproximate, []string{counter, unmapped}},
	"method:per_second": {"per_second(sum:a{*})", `sum(rate(a[1m]))`, ir.GradeApproximate, []string{counter, unmapped}},
	"method:as_count":   {"sum:a{*}.as_count()", `sum(increase(a[1m]))`, ir.GradeApproximate, []string{counter, unmapped}},
	"method:diff":       {"diff(sum:a{*})", `sum(delta(a[1m]))`, ir.GradeApproximate, []string{NoteDiffAsDelta, unmapped}},
	"method:rollup":     {"sum:a{*}.rollup(max)", `sum(max_over_time(a[1m]))`, ir.GradeApproximate, []string{unmapped, NoteRollupAlignment}},
	"method:fill":       {"sum:a{*}.fill(null)", `sum(a)`, ir.GradeApproximate, []string{NoteFillDropped, unmapped, gauge}},
	"method:per_minute": {"per_minute(sum:a{*})", `sum(rate(a[1m])) * 60`, ir.GradeApproximate, []string{counter, unmapped}},
	"method:per_hour":   {"per_hour(sum:a{*})", `sum(rate(a[1m])) * 3600`, ir.GradeApproximate, []string{counter, unmapped}},
	"method:abs":        {"abs(sum:a{*})", `abs(sum(a))`, ir.GradeApproximate, []string{unmapped, gauge}},
	"method:clamp_min":  {"clamp_min(sum:a{*}, 0)", `clamp_min(sum(a), 0)`, ir.GradeApproximate, []string{unmapped, gauge}},
	"method:clamp_max":  {"clamp_max(sum:a{*}, 100)", `clamp_max(sum(a), 100)`, ir.GradeApproximate, []string{unmapped, gauge}},
	"method:timeshift":  {"timeshift(sum:a{*}, -300)", `sum(a offset 5m)`, ir.GradeApproximate, []string{unmapped, gauge}},

	// Deliberately unmapped: each must be manual with a blocking note.
	"manual:percentile":         {"p95:a{*}", "", ir.GradeManual, []string{NoteUnsupportedFunction}},
	"manual:unknown function":   {"anomalies(sum:a{*}, 'basic', 2)", "", ir.GradeManual, []string{NoteUnsupportedFunction}},
	"manual:rollup percentile":  {"sum:a{*}.rollup(p90, 60)", "", ir.GradeManual, []string{NoteUnsupportedFunction}},
	"manual:future timeshift":   {"timeshift(sum:a{*}, 300)", "", ir.GradeManual, []string{NoteUnsupportedCombination}},
	"manual:rate of arithmetic": {"(sum:a{*} - sum:b{*}).as_rate()", "", ir.GradeManual, []string{NoteUnsupportedCombination}},
}

func TestFunctionMappings(t *testing.T) {
	keys := make([]string, 0, len(functionCases))
	for k := range functionCases {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		c := functionCases[k]
		t.Run(k, func(t *testing.T) {
			got, notes, g, err := Translate(mustParse(t, c.query), Options{SampleInterval: 15 * time.Second})
			if err != nil {
				t.Fatalf("Translate(%q): %v", c.query, err)
			}
			want := append([]string(nil), c.notes...)
			sort.Strings(want)
			if got != c.want || g != c.grade || !reflect.DeepEqual(codes(notes), want) {
				t.Errorf("Translate(%q)\n got: %q [%s] %v\nwant: %q [%s] %v", c.query, got, g, codes(notes), c.want, c.grade, want)
			}
			if got != "" {
				if _, err := promParser.ParseExpr(got); err != nil {
					t.Errorf("output does not parse as PromQL: %v", err)
				}
			}
		})
	}
}

// Every entry of every mapping table needs a case, so a new mapping cannot
// land without a test.
func TestEveryMappedFunctionHasACase(t *testing.T) {
	var want []string
	for k := range spaceAggs {
		want = append(want, "space:"+k)
	}
	for k := range timeAggFuncs {
		want = append(want, "time:"+k)
	}
	for k := range rollupFuncs {
		want = append(want, "rollup:"+k)
	}
	for k := range binaryOps {
		want = append(want, "op:"+k)
	}
	for k := range offsetFuncs {
		want = append(want, "offset:"+k)
	}
	for _, k := range methodFuncs {
		want = append(want, "method:"+k)
	}
	for _, k := range want {
		if _, ok := functionCases[k]; !ok {
			t.Errorf("mapping %s has no case in functionCases", k)
		}
	}
}
