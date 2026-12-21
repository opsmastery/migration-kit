package lang

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/opsmastery/migration-kit/internal/ir"
)

// The reading of each query, pinned. The first five are the queries the
// trial tenant held (testdata/dynatrace); the rest are synthetic.
func TestReadDQL(t *testing.T) {
	cases := []struct {
		name, query, reads string
		signal             ir.Signal
		errHas             string
	}{
		{"tenant: detector", "timeseries sum(tvt.seed.checkout.errors), by: {region}",
			`{"metrics":[{"key":"tvt.seed.checkout.errors","by":["region"]}]}`, ir.SignalMetrics, ""},
		{"tenant: SLO", "timeseries {total = sum(tvt.seed.checkout.requests), errors = sum(tvt.seed.checkout.errors)} | fieldsAdd sli = ((total[] - errors[]) / total[]) * 100 | fieldsRemove total, errors",
			`{"metrics":[{"key":"tvt.seed.checkout.errors"},{"key":"tvt.seed.checkout.requests"}]}`, ir.SignalMetrics, ""},
		{"tenant: tile 0", "timeseries sum(tvt.seed.checkout.requests), by: {region}",
			`{"metrics":[{"key":"tvt.seed.checkout.requests","by":["region"]}]}`, ir.SignalMetrics, ""},
		{"tenant: tile 1", "timeseries avg(tvt.seed.checkout.cart_value), by: {region}",
			`{"metrics":[{"key":"tvt.seed.checkout.cart_value","by":["region"]}]}`, ir.SignalMetrics, ""},
		{"tenant: notebook section", "timeseries avg(tvt.seed.notebook_only.latency_ms), by: {region}",
			`{"metrics":[{"key":"tvt.seed.notebook_only.latency_ms","by":["region"]}]}`, ir.SignalMetrics, ""},

		{"a filter on the timeseries", `timeseries avg(dt.host.cpu.usage), by: {dt.entity.host}, filter: {startsWith(host.name, "prod")}`,
			`{"metrics":[{"key":"dt.host.cpu.usage","by":["dt.entity.host"],"filtered":["host.name"]}]}`, ir.SignalMetrics, ""},
		{"the metrics command lists every dimension", `metrics | filter metric.key == "a.b"`,
			`{"metrics":[{"key":"a.b","allDimensions":true}]}`, ir.SignalMetrics, ""},
		{"logs", `fetch logs | filter loglevel == "ERROR" and contains(content, "timeout") | summarize count(), by: {k8s.namespace.name}`,
			`{"tables":["logs"]}`, ir.SignalLogs, ""},
		{"spans", `fetch spans | filter service.name == "checkout"`,
			`{"tables":["spans"]}`, ir.SignalTraces, ""},
		{"another table has no signal", "fetch dt.entity.host",
			`{"tables":["dt.entity.host"]}`, "", ""},
		{"two signals have none", "timeseries sum(a.b) | append [fetch logs | limit 1]",
			`{"metrics":[{"key":"a.b"}],"tables":["logs"]}`, "", ""},
		{"describe reads no telemetry", "describe logs", `{}`, "", ""},
		{"empty", "", `{}`, "", ""},

		// Not understood: assumed, never "reads nothing".
		{"an unknown command", "fetch logs | someNewCommand x",
			`{"tables":["logs"],"assumed":true}`, "", ""},
		{"an unknown command after a metric", "timeseries sum(a.b), by: {x} | someNewCommand",
			`{"metrics":[{"key":"a.b","by":["x"],"allDimensions":true}],"assumed":true}`, "", ""},
		{"a syntax error", "timeseries sum(",
			`{"assumed":true}`, "", "missing )"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			reads, signal, err := ReadDQL(c.query)
			got, _ := json.Marshal(reads)
			if string(got) != c.reads || signal != c.signal {
				t.Errorf("ReadDQL(%q)\n got %s, signal %q\nwant %s, signal %q", c.query, got, signal, c.reads, c.signal)
			}
			if (err == nil) != (c.errHas == "") || (err != nil && !strings.Contains(err.Error(), c.errHas)) {
				t.Errorf("err = %v, want %q", err, c.errHas)
			}
			if err != nil && !reads.Assumed {
				t.Error("an error without an assumed reading")
			}
		})
	}
}

// Metric selectors exist only on the classic tier, which no tenant
// answer was recorded for. Every case here is synthetic.
func TestReadDynatraceSelector(t *testing.T) {
	cases := []struct{ name, selector, reads, errHas string }{
		{"split and aggregate", `builtin:host.cpu.usage:splitBy("dt.entity.host"):avg`,
			`{"metrics":[{"key":"builtin:host.cpu.usage","by":["dt.entity.host"]}]}`, ""},
		{"a filter, every dimension merged", `builtin:service.response.time:filter(eq("dt.entity.service","SERVICE-1")):splitBy():percentile(90)`,
			`{"metrics":[{"key":"builtin:service.response.time","filtered":["dt.entity.service"]}]}`, ""},
		{"an entity selector may depend on anything", `builtin:host.cpu.usage:filter(in("dt.entity.host",entitySelector("type(HOST),tag(prod)"))):splitBy():avg`,
			`{"metrics":[{"key":"builtin:host.cpu.usage","filtered":["dt.entity.host"],"allDimensions":true}]}`, ""},
		{"no splitBy keeps every dimension", `custom.requests:avg`,
			`{"metrics":[{"key":"custom.requests","allDimensions":true}]}`, ""},
		{"not understood", `a.b:splitBy(`,
			`{"metrics":[{"key":"a.b","allDimensions":true}],"assumed":true}`, "expected an argument"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			reads, err := ReadDynatraceSelector(c.selector)
			got, _ := json.Marshal(reads)
			if string(got) != c.reads {
				t.Errorf("ReadDynatraceSelector(%q)\n got %s\nwant %s", c.selector, got, c.reads)
			}
			if (err == nil) != (c.errHas == "") || (err != nil && !strings.Contains(err.Error(), c.errHas)) {
				t.Errorf("err = %v, want %q", err, c.errHas)
			}
		})
	}
}

func FuzzReadDQL(f *testing.F) {
	for _, s := range []string{"timeseries sum(a.b), by: {x}", "fetch logs | filter a == \"b\"", "timeseries sum(", "", "| |", "fetch `"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, q string) {
		reads, _, err := ReadDQL(q)
		if err != nil && !reads.Assumed {
			t.Errorf("ReadDQL(%q): an error without an assumed reading", q)
		}
	})
}
