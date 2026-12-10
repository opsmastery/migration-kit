package promtest

import (
	"encoding/json"
	"github.com/opsmastery/migration-kit/internal/mapping"
	"github.com/opsmastery/migration-kit/mappings"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/translate"
)

func rulesFrom(t *testing.T, data []byte) []Rule {
	t.Helper()
	rules, err := ReadRules(data)
	if err != nil {
		t.Fatal(err)
	}
	return rules
}

func corpusRules(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "datadog", "snapshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	var snap ir.Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	// The shipped mapping packs, as opsmk translate uses by default, so the
	// generator meets mapped rules (where matchers, scale, counter reads).
	set, err := mapping.Load(mappings.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	out, err := translate.Run(snap, translate.Options{GeneratedAt: time.Unix(0, 0), Mappings: set})
	if err != nil {
		t.Fatal(err)
	}
	return out.RuleFile
}

// With PROMTOOL set (path to promtool): every corpus rule gets a test or a
// reason, and the generated file passes "promtool test rules". It takes a
// few minutes, so it is opt-in (make promtool-test).
func TestCorpus(t *testing.T) {
	promtool := os.Getenv("PROMTOOL")
	if promtool == "" {
		t.Skip("set PROMTOOL to the promtool binary to run the corpus check")
	}
	ruleFile := corpusRules(t)
	rules := rulesFrom(t, ruleFile)
	f, outs := Generate(rules, "rules.yaml")
	gen := 0
	reasons := map[string]int{}
	for _, o := range outs {
		if o.Generated {
			gen++
		} else {
			reasons[o.Reason]++
		}
	}
	t.Logf("%d of %d rules have a test; skipped: %v", gen, len(rules), reasons)
	if gen < len(rules)*9/10 {
		t.Errorf("only %d of %d rules got a test", gen, len(rules))
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "rules.yaml"), ruleFile, 0o644); err != nil {
		t.Fatal(err)
	}
	data, err := f.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tests.yaml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(promtool, "test", "rules", "tests.yaml")
	cmd.Dir = dir
	outb, err := cmd.CombinedOutput()
	if err != nil {
		s := string(outb)
		if len(s) > 4000 {
			s = s[:4000]
		}
		t.Fatalf("promtool test rules failed: %v\n%s", err, s)
	}
	if !strings.Contains(string(outb), "SUCCESS") {
		t.Errorf("promtool output: %s", outb)
	}
}

// One rule of each shape the writer produces gets a test whose assertions
// match the engine: quiet before, firing with the grouped labels after.
func TestShapes(t *testing.T) {
	rules := []Rule{
		{Alert: "gauge", Expr: `avg_over_time((avg by (host) (system_load_1{env="prod"}))[5m:1m]) > 4`, Labels: map[string]string{"severity": "critical"}},
		{Alert: "below", Expr: `sum_over_time((avg by (host) (queue_depth{env="staging"}))[1h:1m]) < 62`},
		{Alert: "counter", Expr: `sum_over_time((sum(increase(orders{env="prod"}[1m])))[5m:1m]) > 84`},
		{Alert: "ratio", Expr: `sum_over_time((sum by (host) (increase(errors{service="checkout"}[1m])) / sum by (host) (increase(hits{service="checkout"}[1m])) * 100)[5m:1m]) > 5`},
		{Alert: "for", Expr: `max_by_host > 1`, For: 5 * time.Minute},
		{Alert: "week", Expr: `avg_over_time(x[5m] offset 1w) > 1`},
		{Alert: "equality", Expr: `x == 1`},
		{Alert: "regex", Expr: `x{a=~"b.*c"} > 1`},
		{Alert: "summary", Expr: `y > 1`, Annotations: map[string]string{"summary": `on {{"{{"}}host.name{{"}}"}}`}},
	}
	f, outs := Generate(rules, "rules.yaml")
	want := map[string]bool{"gauge": true, "below": true, "counter": true, "ratio": true, "for": true, "summary": true}
	for _, o := range outs {
		if o.Generated != want[o.Alert] {
			t.Errorf("%s: generated %v (%s)", o.Alert, o.Generated, o.Reason)
		}
	}
	byName := map[string]Test{}
	for _, tc := range f.Tests {
		byName[tc.Name] = tc
	}
	g := byName["gauge"]
	if len(g.AlertRuleTest) != 2 || len(g.AlertRuleTest[0].ExpAlerts) != 0 {
		t.Fatalf("gauge: %+v", g)
	}
	l := g.AlertRuleTest[1].ExpAlerts[0].ExpLabels
	if l["host"] != "opsmk-test" || l["severity"] != "critical" || l["alertname"] != "gauge" || l["__name__"] != "" {
		t.Errorf("gauge labels: %v", l)
	}
	if a := byName["summary"].AlertRuleTest[1].ExpAlerts[0].ExpAnnotations["summary"]; a != "on {{host.name}}" {
		t.Errorf("summary annotation = %q", a)
	}
	fr := byName["for"].AlertRuleTest
	if q, fi := minutes(fr[0].EvalTime), minutes(fr[1].EvalTime); fi-q < 5 {
		t.Errorf("for: quiet %s, firing %s", fr[0].EvalTime, fr[1].EvalTime)
	}
	if _, err := f.Marshal(); err != nil {
		t.Error(err)
	}
}

func minutes(s string) int {
	d, _ := time.ParseDuration(s)
	return int(d.Minutes())
}

func TestActive(t *testing.T) {
	// A step from 1 to 0 at minute 10: "svc_up < 1" holds from minute 10;
	// the last sample (minute 14) stays visible for the 5-minute lookback,
	// which excludes its left edge, so until minute 18.
	got, err := Active(`svc_up < 1`, []string{`svc_up{env="prod"} 1x9 0x4`}, time.Minute, 25)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]int{`{env="prod"}`: {10, 11, 12, 13, 14, 15, 16, 17, 18}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if _, err := Active(`svc_up`, []string{`svc_up{`}, time.Minute, 5); err == nil {
		t.Error("bad series accepted")
	}
}
