// Package synth generates synthetic Datadog assets in the shapes the Datadog
// API uses, for tests and for the lab seeder (lab/ddseed). Everything is
// invented and deterministic: the same arguments always give the same assets.
// Host metric names are public Datadog Agent names; the rest are made up.
package synth

import (
	"fmt"
	"strings"
)

// Monitor is a monitor in the shape GET /api/v1/monitor returns, including
// fields the reader ignores, to prove unknown fields are tolerated.
type Monitor struct {
	ID       int64          `json:"id"`
	Name     string         `json:"name"`
	Type     string         `json:"type"`
	Query    string         `json:"query"`
	Message  string         `json:"message"`
	Tags     []string       `json:"tags"`
	Priority *int           `json:"priority"`
	Options  map[string]any `json:"options"`
	State    string         `json:"overall_state"`
}

type metricDef struct {
	name    string
	counter bool
}

// Invented estate, loosely modelled on a web shop. Nothing comes from a real
// account; host metric names are public Datadog Agent names.
var (
	gauges = []metricDef{
		{"system.cpu.user", false}, {"system.load.1", false}, {"system.load.5", false},
		{"system.mem.usable", false}, {"system.disk.in_use", false}, {"jvm.heap_memory", false},
		{"redis.mem.used", false}, {"postgresql.connections", false}, {"shop.queue.depth", false},
	}
	counters = []metricDef{
		{"trace.http.request.hits", true}, {"trace.http.request.errors", true},
		{"shop.checkout.orders", true}, {"shop.payment.failures", true}, {"nginx.net.request", true},
	}
	scopes    = []string{"*", "env:prod", "env:prod,service:checkout", "env:staging", "region:eu-west-1,env:prod"}
	groupBys  = []string{"", " by {host}", " by {service}", " by {service,env}"}
	timeAggs  = []string{"avg", "max", "min", "sum"} // Datadog metric monitors accept these
	windows   = []string{"last_5m", "last_10m", "last_15m", "last_1h", "last_4h"}
	compare   = []string{">", ">=", "<", "<="}
	teams     = []string{"platform", "payments", "checkout", "search", "data"}
	rollups   = []string{"avg", "max", "min", "sum"}
	wrapFuncs = []string{"abs(%s)", "clamp_min(%s, 0)", "week_before(%s)", "timeshift(%s, -3600)", "diff(%s)", "per_minute(%s)"}
	// Shapes the PromQL writer must refuse. Each becomes manual with a note,
	// except the log alert, which the LogQL writer now translates to a Loki
	// rule. The list stays as it is so the corpus does not change.
	manualQueries = []struct{ typ, query string }{
		{"query alert", "avg(last_4h):anomalies(avg:system.cpu.user{env:prod}, 'basic', 2) >= 1"},
		{"query alert", "max(next_1d):forecast(avg:system.disk.in_use{*}, 'linear', 1) >= 0.95"}, // forecasts look ahead
		{"query alert", "avg(last_15m):outliers(avg:system.load.1{*} by {host}, 'DBSCAN', 3) > 0"},
		{"metric alert", "avg(last_5m):p99:trace.http.request{env:prod} > 2"},
		{"log alert", `logs("service:checkout status:error").index("*").rollup("count").last("5m") > 50`},
		{"trace-analytics alert", `trace-analytics("service:payments @http.status_code:5*").rollup("count").last("10m") > 20`},
		{"service check", `"http.can_connect".over("env:prod").by("host").last(3).count_by_status()`},
		{"composite", "1001 && 1002"},
		{"metric alert", "avg(last_5m):avg:shop.queue.depth{!env:dev} > 100"},
		{"metric alert", "sum(last_5m):sum:shop.checkout.orders{*}.as_count() - sum:shop.checkout.orders{*}.as_count() > 1"}, // as_count needs sum
	}
)

// Monitors builds n monitors deterministically: components are picked by
// index with different strides, so no two monitors share every choice. The
// same n always gives the same monitors, and a smaller n gives a prefix.
func Monitors(n int) []Monitor {
	out := make([]Monitor, 0, n)
	for i := 0; i < n; i++ {
		id := int64(100000 + i)
		team := teams[i%len(teams)]
		scope := scopes[(i/2)%len(scopes)]
		by := groupBys[(i/3)%len(groupBys)]
		window := windows[(i/5)%len(windows)]
		op := compare[(i/7)%len(compare)]
		threshold := float64(10 + (i*37)%90)
		var typ, query, desc string

		switch shape := i % 8; shape {
		case 0, 1: // gauge threshold
			m := gauges[i%len(gauges)]
			agg := timeAggs[(i/8)%len(timeAggs)] // i%8 is 0 or 1 here, so i/2 would step by 4
			typ, desc = "metric alert", m.name+" threshold"
			query = fmt.Sprintf("%s(%s):avg:%s{%s}%s %s %g", agg, window, m.name, scope, by, op, threshold)
		case 2: // counter as_count summed over the window
			m := counters[i%len(counters)]
			typ, desc = "query alert", m.name+" count"
			query = fmt.Sprintf("sum(%s):sum:%s{%s}%s.as_count() > %g", window, m.name, scope, by, threshold)
		case 3: // counter as_rate
			m := counters[(i/3)%len(counters)]
			typ, desc = "query alert", m.name+" rate"
			query = fmt.Sprintf("avg(%s):sum:%s{%s}%s.as_rate() > %g", window, m.name, scope, by, threshold)
		case 4: // error ratio in percent
			typ, desc = "query alert", "error ratio"
			threshold = float64(1 + i%9)
			query = fmt.Sprintf("sum(%s):sum:trace.http.request.errors{%s}%s.as_count() / sum:trace.http.request.hits{%s}%s.as_count() * 100 > %g",
				window, scope, by, scope, by, threshold)
		case 5: // rollup on a gauge
			m := gauges[(i/5)%len(gauges)]
			typ, desc = "metric alert", m.name+" rollup"
			query = fmt.Sprintf("avg(%s):avg:%s{%s}%s.rollup(%s, %d) %s %g",
				window, m.name, scope, by, rollups[i%len(rollups)], 60*(1+i%5), op, threshold)
		case 6: // wrapped in a function
			m := gauges[(i/7)%len(gauges)]
			typ, desc = "metric alert", m.name+" function"
			inner := fmt.Sprintf("avg:%s{%s}%s", m.name, scope, by)
			query = fmt.Sprintf("avg(%s):%s %s %g", window, fmt.Sprintf(wrapFuncs[(i/8)%len(wrapFuncs)], inner), op, threshold)
		case 7: // shapes that must stay manual
			mq := manualQueries[(i/8)%len(manualQueries)]
			typ, query, desc = mq.typ, mq.query, "needs review"
		}

		thresholds := map[string]any{"critical": threshold}
		// Shapes with a fixed threshold range get no generated warning: a
		// service check counts check runs (at most the last(N) it reads),
		// and an anomaly monitor's threshold is a fraction from 0 to 1.
		fixed := typ == "service check" || strings.Contains(query, "anomalies(")
		switch {
		case typ == "service check":
			threshold = 2
			thresholds["critical"] = threshold
		case strings.Contains(query, "anomalies("):
			threshold = 1
			thresholds["critical"] = threshold
		}
		if i%3 == 0 && !fixed {
			thresholds["warning"] = threshold * 0.8
		}
		if i%29 == 0 && !fixed {
			thresholds["critical"] = threshold + 5 // disagrees with the query: THRESHOLD_MISMATCH
		}
		opts := map[string]any{
			"thresholds":          thresholds,
			"notify_no_data":      i%11 == 0,
			"renotify_interval":   0,
			"include_tags":        true,
			"require_full_window": i%2 == 0,
		}
		var prio *int
		if i%4 == 0 {
			p := 1 + i%5
			prio = &p
		}
		name := fmt.Sprintf("[%s] %s (%d)", team, desc, i)
		if i%6 == 0 {
			// Datadog's own monitor templates name monitors with template
			// variables; Prometheus annotations must not parse them.
			name += " on {{host.name}}"
		}
		out = append(out, Monitor{
			ID:       id,
			Name:     name,
			Type:     typ,
			Query:    query,
			Message:  "Synthetic monitor for the opsmk test corpus.",
			Tags:     []string{"team:" + team, "corpus:synthetic"},
			Priority: prio,
			Options:  opts,
			State:    []string{"OK", "Alert", "Warn", "No Data"}[i%4],
		})
	}
	return out
}
