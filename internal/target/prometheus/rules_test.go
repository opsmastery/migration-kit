package prometheus

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"text/template"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/lang"
)

var update = flag.Bool("update", false, "rewrite golden files")

// monitor builds an asset the way the Datadog reader does for a parsed
// metric monitor: approximate with a parse note, or manual if parsing failed.
func monitor(t *testing.T, id, name, query, raw string) ir.Asset {
	t.Helper()
	a := ir.Asset{
		ID:      "datadog-monitor-" + id,
		Kind:    ir.KindMonitor,
		Title:   name,
		Origin:  ir.Origin{Vendor: "datadog", ID: id, Name: name},
		Queries: []ir.Query{{Language: "datadog-query", Text: query, Signal: ir.SignalMetrics}},
		Raw:     []byte(raw),
	}
	expr, err := lang.ParseDatadogQuery(query)
	if err != nil {
		a.Grade = ir.GradeManual
		a.Notes = []ir.Note{{Code: "QUERY_PARSE_ERROR", Message: err.Error()}}
		return a
	}
	a.Queries[0].Expr = expr
	a.Grade = ir.GradeApproximate
	a.Notes = []ir.Note{{Code: "QUERY_PARSED_UNVERIFIED", Message: "parsed"}}
	return a
}

func goldenAssets(t *testing.T) []ir.Asset {
	logs := monitor(t, "106", "Error logs", "sum:a{*} > 1", "")
	logs.Queries[0].Signal = ir.SignalLogs
	return []ir.Asset{
		monitor(t, "101", "High CPU on prod hosts", "avg(last_5m):avg:system.cpu.user{env:prod} by {host} > 80",
			`{"options":{"thresholds":{"critical":80,"warning":70}}}`),
		monitor(t, "102", "5xx spike", "sum(last_10m):sum:http.requests{status:500}.as_count() > 100",
			`{"options":{"thresholds":{"critical":100},"notify_no_data":true}}`),
		monitor(t, "103", "Error ratio %", "max(last_15m):(sum:errors{*} - sum:retries{*}) / sum:requests{*} * 100 >= 5",
			`{"options":{"thresholds":{"critical":4}}}`),
		monitor(t, "104", "Disk anomalies", "avg(last_1h):anomalies(avg:disk.used{*}, 'basic', 2) >= 1", ""),
		monitor(t, "105", "Boolean filter", "avg(last_5m):sum:a{env:prod OR env:dev} > 1", ""),
		logs,
		monitor(t, "107", "No threshold", "sum:a{*}", ""),
	}
}

func TestWriteRulesGolden(t *testing.T) {
	res, err := WriteRules(goldenAssets(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", "golden", "promql-rules.yaml")
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, res.RuleFile, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test -update to create it)", err)
	}
	if !bytes.Equal(res.RuleFile, want) {
		t.Errorf("rule file differs from %s (run go test -update after checking the diff)\n got:\n%s", path, res.RuleFile)
	}
}

// The golden file must stay loadable by Prometheus.
func TestGoldenIsValidPrometheus(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "golden", "promql-rules.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	groups, errs := ParseRuleFile(data)
	if len(errs) > 0 {
		t.Fatalf("rulefmt: %v", errs)
	}
	n := 0
	for _, g := range groups.Groups {
		for _, r := range g.Rules {
			n++
			if _, err := promParser.ParseExpr(r.Expr); err != nil {
				t.Errorf("rule %s: %v", r.Alert, err)
			}
		}
	}
	if n == 0 {
		t.Error("golden file has no rules")
	}
}

func TestWriteRulesGrades(t *testing.T) {
	res, err := WriteRules(goldenAssets(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		grade ir.Grade
		notes []string // writer notes only, after the reader's
	}{
		"101": {ir.GradeApproximate, []string{unmapped, gauge, sub}},
		"102": {ir.GradeApproximate, []string{counter, NoteCounterRangeWidened, unmapped, NoteNoDataNotTranslated, sub}},
		"103": {ir.GradeApproximate, []string{unmapped, gauge, NoteThresholdMismatch, sub}},
		"104": {ir.GradeManual, []string{NoteUnsupportedFunction}},
		"105": {ir.GradeManual, nil}, // reader already manual; nothing added
		"106": {ir.GradeManual, []string{NoteNotAMetricQuery}},
		"107": {ir.GradeManual, []string{NoteNoThreshold}},
	}
	if len(res.Assets) != len(want) {
		t.Fatalf("got %d assets, want %d", len(res.Assets), len(want))
	}
	var manual []string
	for _, a := range res.Assets {
		w := want[a.Origin.ID]
		got := codes(a.Notes[1:]) // drop the reader's note
		if a.Grade != w.grade || !reflect.DeepEqual(got, w.notes) {
			t.Errorf("monitor %s: [%s] %v, want [%s] %v", a.Origin.ID, a.Grade, got, w.grade, w.notes)
		}
		if err := a.ValidateGraded(); err != nil {
			t.Error(err)
		}
		if a.Grade == ir.GradeManual {
			manual = append(manual, a.Origin.ID)
		}
	}
	var gotManual []string
	for _, a := range res.Manual {
		gotManual = append(gotManual, a.Origin.ID)
	}
	if !reflect.DeepEqual(gotManual, manual) {
		t.Errorf("Manual = %v, want %v", gotManual, manual)
	}
}

func TestWriteRulesDoesNotMutateInput(t *testing.T) {
	in := goldenAssets(t)
	before := len(in[0].Notes)
	if _, err := WriteRules(in, Options{}); err != nil {
		t.Fatal(err)
	}
	if len(in[0].Notes) != before || in[0].Grade != ir.GradeApproximate {
		t.Error("WriteRules changed its input")
	}
}

func TestWriteRulesWarningRule(t *testing.T) {
	res, err := WriteRules(goldenAssets(t)[:1], Options{})
	if err != nil {
		t.Fatal(err)
	}
	groups, errs := ParseRuleFile(res.RuleFile)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	rules := groups.Groups[0].Rules
	if len(rules) != 2 {
		t.Fatalf("got %d rules, want critical and warning", len(rules))
	}
	crit, warn := rules[0], rules[1]
	if crit.Alert != "High_CPU_on_prod_hosts_101" || warn.Alert != "High_CPU_on_prod_hosts_101_warning" {
		t.Errorf("alert names %q, %q", crit.Alert, warn.Alert)
	}
	if !strings.HasSuffix(crit.Expr, "> 80") || !strings.HasSuffix(warn.Expr, "> 70") ||
		strings.TrimSuffix(crit.Expr, "80") != strings.TrimSuffix(warn.Expr, "70") {
		t.Errorf("warning rule must share the left side: %q / %q", crit.Expr, warn.Expr)
	}
	if crit.Labels["severity"] != "critical" || warn.Labels["severity"] != "warning" {
		t.Errorf("severities %v / %v", crit.Labels, warn.Labels)
	}
}

func TestWriteRulesErrors(t *testing.T) {
	dash := ir.Asset{ID: "d", Kind: ir.KindDashboard, Origin: ir.Origin{Vendor: "datadog", ID: "1"}}
	if _, err := WriteRules([]ir.Asset{dash}, Options{}); err == nil {
		t.Error("a dashboard must be rejected")
	}
	bad := monitor(t, "1", "x", "avg(last_5m):sum:a{*} > 1", `{"options":`)
	if _, err := WriteRules([]ir.Asset{bad}, Options{}); err == nil {
		t.Error("broken raw JSON must be an error")
	}
}

func TestWriteRulesQueryCount(t *testing.T) {
	a := monitor(t, "1", "x", "avg(last_5m):sum:a{*} > 1", "")
	a.Queries = append(a.Queries, a.Queries[0])
	res, err := WriteRules([]ir.Asset{a}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Assets[0]; got.Grade != ir.GradeManual || codes(got.Notes[1:])[0] != NoteUnexpectedQueryCount {
		t.Errorf("got [%s] %v", got.Grade, codes(got.Notes))
	}
}

func TestWriteRulesEmpty(t *testing.T) {
	res, err := WriteRules(nil, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, errs := ParseRuleFile(res.RuleFile); len(errs) > 0 {
		t.Errorf("empty rule file invalid: %v\n%s", errs, res.RuleFile)
	}
}

func TestAlertName(t *testing.T) {
	for title, want := range map[string]string{
		"High CPU (prod) -- hosts!": "High_CPU_prod_hosts_7",
		"__x__":                     "x_7",
		"":                          "datadog_monitor_7",
		"日本":                        "datadog_monitor_7",
	} {
		if got := alertName(ir.Asset{Title: title, Origin: ir.Origin{ID: "7"}}); got != want {
			t.Errorf("alertName(%q) = %q, want %q", title, got, want)
		}
	}
}

// Exprs holds each translated asset's critical expression, matching the
// first rule written for it, and nothing for manual assets.
func TestWriteRulesExprs(t *testing.T) {
	res, err := WriteRules(goldenAssets(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	groups, errs := ParseRuleFile(res.RuleFile)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	critical := map[string]string{} // opsmk_source_id → expr
	for _, r := range groups.Groups[0].Rules {
		if r.Labels["severity"] == "critical" {
			critical["datadog-monitor-"+r.Labels["opsmk_source_id"]] = r.Expr
		}
	}
	if !reflect.DeepEqual(res.Exprs, critical) {
		t.Errorf("Exprs = %v, want %v", res.Exprs, critical)
	}
	for _, a := range res.Manual {
		if _, ok := res.Exprs[a.ID]; ok {
			t.Errorf("manual asset %s has an expression", a.ID)
		}
	}
}

// Datadog monitor names often hold template variables such as {{host.name}}.
// Prometheus parses annotations as templates, so they must render literally.
func TestTemplateVariablesInNameAreEscaped(t *testing.T) {
	for _, title := range []string{
		"CPU usage is high for host {{host.name}}",
		"Disk {{device.name}} on {{ host.name }} is {{#is_alert}}bad{{/is_alert}}",
		"unbalanced }} and {{",
		`quotes "{{x}}" and back\slash`,
	} {
		a := monitor(t, "1", title, "avg(last_5m):avg:a{*} > 1", "")
		res, err := WriteRules([]ir.Asset{a}, Options{})
		if err != nil {
			t.Fatalf("%q: %v", title, err)
		}
		groups, errs := ParseRuleFile(res.RuleFile)
		if len(errs) > 0 {
			t.Fatalf("%q: %v", title, errs)
		}
		summary := groups.Groups[0].Rules[0].Annotations["summary"]
		var b strings.Builder
		tmpl, err := template.New("s").Parse(summary)
		if err != nil {
			t.Fatalf("%q: summary is not a valid template: %v", title, err)
		}
		if err := tmpl.Execute(&b, nil); err != nil {
			t.Fatalf("%q: %v", title, err)
		}
		if b.String() != title {
			t.Errorf("summary renders as %q, want %q", b.String(), title)
		}
		found := false
		for _, n := range res.Assets[0].Notes {
			found = found || n.Code == NoteTemplateVarsLiteral
		}
		if !found {
			t.Errorf("%q: no %s note", title, NoteTemplateVarsLiteral)
		}
	}
}
