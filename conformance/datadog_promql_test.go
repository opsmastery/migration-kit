// Package conformance runs the translation corpus. See README.md.
package conformance

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/promql/parser"
	"gopkg.in/yaml.v3"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/lang"
	"github.com/opsmastery/migration-kit/internal/mapping"
	"github.com/opsmastery/migration-kit/internal/parity/promtest"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
	"github.com/opsmastery/migration-kit/mappings"
)

type promqlCase struct {
	Name string `yaml:"name"`
	// Mappings: "" for none (names are only sanitised), "builtin" for the
	// shipped mapping packs (mappings/), "testdata" for the test-only packs
	// in testdata-packs/, applied by the writer.
	Mappings string `yaml:"mappings"`
	// SampleInterval is the writer's sample interval; default the writer's.
	SampleInterval string `yaml:"sample_interval"`
	Source         struct {
		Query   string `yaml:"query"`
		Monitor struct {
			Type       string             `yaml:"type"`
			Thresholds map[string]float64 `yaml:"thresholds"`
			NoData     bool               `yaml:"notify_no_data"`
		} `yaml:"monitor"`
	} `yaml:"source"`
	Expected struct {
		Expr        string   `yaml:"expr"`
		WarningExpr string   `yaml:"warning_expr"`
		Grade       ir.Grade `yaml:"grade"`
		Notes       []string `yaml:"notes"`
		// Labels is the rule's opsmk_labels annotation (renamed tags).
		Labels string `yaml:"labels"`
	} `yaml:"expected"`
	// Fixture and ExpectedResult: see docs/design/fixture-evaluation.md.
	Fixture *struct {
		Interval string   `yaml:"interval"` // default 1m
		Minutes  int      `yaml:"minutes"`  // default 30
		Series   []string `yaml:"series"`
	} `yaml:"fixture"`
	ExpectedResult *struct {
		Critical map[string]string `yaml:"critical"`
		Warning  map[string]string `yaml:"warning"`
	} `yaml:"expected_result"`
}

func TestDatadogToPromQL(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("datadog-promql", "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no cases found: %v", err)
	}
	names := map[string]string{}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var c promqlCase
		dec := yaml.NewDecoder(strings.NewReader(string(data)))
		dec.KnownFields(true)
		if err := dec.Decode(&c); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if c.Name == "" || c.Source.Query == "" || !c.Expected.Grade.Valid() {
			t.Fatalf("%s: name, source.query and a valid expected.grade are required", file)
		}
		if (c.Fixture == nil) != (c.ExpectedResult == nil) {
			t.Fatalf("%s: fixture and expected_result come together", file)
		}
		if c.Expected.Grade == ir.GradeExact && c.Fixture == nil {
			t.Fatalf("%s: exact needs a fixture that passes", file)
		}
		if other, dup := names[c.Name]; dup {
			t.Fatalf("%s: name %q already used by %s", file, c.Name, other)
		}
		names[c.Name] = file
		t.Run(strings.TrimSuffix(filepath.Base(file), ".yaml"), func(t *testing.T) { runPromQLCase(t, c) })
	}
}

func runPromQLCase(t *testing.T, c promqlCase) {
	asset := readerAsset(t, c)
	readerNotes := len(asset.Notes)

	var opts prometheus.Options
	switch c.Mappings {
	case "":
	case "builtin":
		set, err := mapping.Load(mappings.FS, ".")
		if err != nil {
			t.Fatal(err)
		}
		namer, err := set.Namer("datadog", mapping.UnderscoreEscapingWithSuffixes, prometheus.SanitisingMapper{})
		if err != nil {
			t.Fatal(err)
		}
		opts.Names = namer
	case "testdata":
		// Test-only packs for transforms no shipped entry uses yet.
		set, err := mapping.Load(os.DirFS("testdata-packs"), ".")
		if err != nil {
			t.Fatal(err)
		}
		namer, err := set.Namer("datadog", mapping.UnderscoreEscapingWithSuffixes, prometheus.SanitisingMapper{})
		if err != nil {
			t.Fatal(err)
		}
		opts.Names = namer
	default:
		t.Fatalf("mappings: %q is not one of \"\", builtin or testdata", c.Mappings)
	}
	if c.SampleInterval != "" {
		d, err := model.ParseDuration(c.SampleInterval)
		if err != nil {
			t.Fatalf("sample_interval: %v", err)
		}
		opts.SampleInterval = time.Duration(d)
	}
	res, err := prometheus.WriteRules([]ir.Asset{asset}, opts)
	if err != nil {
		t.Fatalf("WriteRules: %v", err)
	}
	got := res.Assets[0]
	if err := got.ValidateGraded(); err != nil {
		t.Error(err)
	}
	if got.Grade != c.Expected.Grade {
		t.Errorf("grade = %s, want %s", got.Grade, c.Expected.Grade)
	}
	gotNotes := codes(got.Notes[readerNotes:])
	wantNotes := append([]string{}, c.Expected.Notes...)
	sort.Strings(wantNotes)
	if !reflect.DeepEqual(gotNotes, wantNotes) {
		t.Errorf("writer notes = %v, want %v", gotNotes, wantNotes)
	}

	groups, errs := prometheus.ParseRuleFile(res.RuleFile)
	if len(errs) > 0 {
		t.Fatalf("rule file invalid: %v", errs)
	}
	var exprs []string
	for _, r := range groups.Groups[0].Rules {
		exprs = append(exprs, r.Expr)
	}
	var want []string
	if c.Expected.Expr != "" {
		want = append(want, c.Expected.Expr)
	}
	if c.Expected.WarningExpr != "" {
		want = append(want, c.Expected.WarningExpr)
	}
	if !reflect.DeepEqual(exprs, want) {
		t.Errorf("rule exprs:\n got: %q\nwant: %q", exprs, want)
	}
	for _, r := range groups.Groups[0].Rules {
		if got := r.Annotations[prometheus.LabelsAnnotation]; got != c.Expected.Labels {
			t.Errorf("%s annotation = %q, want %q", prometheus.LabelsAnnotation, got, c.Expected.Labels)
		}
	}
	if c.Fixture != nil {
		checkFixture(t, c, exprs)
	}
}

// checkFixture evaluates the generated rule expressions over the case's
// fixture and compares the minutes each output label set holds with the
// hand-written expected_result.
func checkFixture(t *testing.T, c promqlCase, exprs []string) {
	t.Helper()
	interval := time.Minute
	if c.Fixture.Interval != "" {
		d, err := model.ParseDuration(c.Fixture.Interval)
		if err != nil {
			t.Fatalf("fixture.interval: %v", err)
		}
		interval = time.Duration(d)
	}
	minutes := c.Fixture.Minutes
	if minutes == 0 {
		minutes = 30
	}
	if len(c.Fixture.Series) == 0 {
		t.Fatal("fixture.series is empty")
	}
	wants := []map[string]string{c.ExpectedResult.Critical}
	names := []string{"critical"}
	if c.Expected.WarningExpr != "" {
		wants, names = append(wants, c.ExpectedResult.Warning), append(names, "warning")
	} else if c.ExpectedResult.Warning != nil {
		t.Fatal("expected_result.warning without a warning_expr")
	}
	if len(exprs) != len(wants) {
		t.Fatalf("%d rules for %d expected results", len(exprs), len(wants))
	}
	for i, expr := range exprs {
		if wants[i] == nil {
			t.Errorf("expected_result.%s is missing", names[i])
			continue
		}
		got, err := promtest.Active(expr, c.Fixture.Series, interval, minutes)
		if err != nil {
			t.Fatalf("%s: %v", names[i], err)
		}
		gotS := map[string]string{}
		for k, ms := range got {
			gotS[k] = minuteRanges(ms)
		}
		want := map[string]string{}
		for k, v := range wants[i] {
			lset, err := parser.NewParser(parser.Options{}).ParseMetric(k)
			if err != nil {
				t.Fatalf("expected_result.%s: label set %q: %v", names[i], k, err)
			}
			if v != "" {
				want[lset.String()] = minuteRanges(parseMinuteRanges(t, v))
			}
		}
		if !reflect.DeepEqual(gotS, want) {
			t.Errorf("%s over the fixture:\n got: %v\nwant: %v", names[i], gotS, want)
		}
	}
}

// minuteRanges writes sorted minutes as "a-b,c".
func minuteRanges(ms []int) string {
	ms = append([]int(nil), ms...)
	sort.Ints(ms)
	var parts []string
	for i := 0; i < len(ms); {
		j := i
		for j+1 < len(ms) && ms[j+1] == ms[j]+1 {
			j++
		}
		if i == j {
			parts = append(parts, strconv.Itoa(ms[i]))
		} else {
			parts = append(parts, fmt.Sprintf("%d-%d", ms[i], ms[j]))
		}
		i = j + 1
	}
	return strings.Join(parts, ",")
}

func parseMinuteRanges(t *testing.T, s string) []int {
	t.Helper()
	var out []int
	for p := range strings.SplitSeq(s, ",") {
		p = strings.TrimSpace(p)
		a, b, isRange := strings.Cut(p, "-")
		lo, err1 := strconv.Atoi(a)
		hi, err2 := lo, error(nil)
		if isRange {
			hi, err2 = strconv.Atoi(b)
		}
		if err1 != nil || err2 != nil || hi < lo {
			t.Fatalf("bad minutes %q", s)
		}
		for m := lo; m <= hi; m++ {
			out = append(out, m)
		}
	}
	return out
}

// readerAsset builds the asset the Datadog reader would produce for this
// monitor: the signal comes from the monitor type, a parsed metric query is
// graded approximate, anything else manual.
func readerAsset(t *testing.T, c promqlCase) ir.Asset {
	t.Helper()
	monType := c.Source.Monitor.Type
	if monType == "" {
		monType = "metric alert"
	}
	signal := ir.Signal("")
	switch monType {
	case "metric alert", "query alert":
		signal = ir.SignalMetrics
	case "log alert":
		signal = ir.SignalLogs
	}
	raw, err := json.Marshal(map[string]any{
		"id": "1", "name": c.Name, "type": monType, "query": c.Source.Query,
		"options": map[string]any{"thresholds": c.Source.Monitor.Thresholds, "notify_no_data": c.Source.Monitor.NoData},
	})
	if err != nil {
		t.Fatal(err)
	}
	a := ir.Asset{
		ID: "datadog-monitor-1", Kind: ir.KindMonitor, Title: c.Name,
		Origin:  ir.Origin{Vendor: "datadog", ID: "1", Name: c.Name},
		Queries: []ir.Query{{Language: "datadog-query", Text: c.Source.Query, Signal: signal}},
		Raw:     raw,
		Grade:   ir.GradeManual,
	}
	if signal != "" && signal != ir.SignalMetrics {
		a.Notes = []ir.Note{{Code: "QUERY_NOT_METRIC", Message: "not a metric query"}}
		return a
	}
	expr, err := lang.ParseDatadogQuery(c.Source.Query)
	if err != nil {
		a.Notes = []ir.Note{{Code: "QUERY_PARSE_ERROR", Message: err.Error()}}
		return a
	}
	a.Queries[0].Expr = expr
	a.Grade = ir.GradeApproximate
	a.Notes = []ir.Note{{Code: "QUERY_PARSED_UNVERIFIED", Message: "parsed"}}
	return a
}

func codes(notes []ir.Note) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, n := range notes {
		if !seen[n.Code] {
			seen[n.Code] = true
			out = append(out, n.Code)
		}
	}
	sort.Strings(out)
	return out
}
