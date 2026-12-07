// Package conformance runs the translation corpus. See README.md.
package conformance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/rulefmt"
	"gopkg.in/yaml.v3"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/lang"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

type promqlCase struct {
	Name   string `yaml:"name"`
	Source struct {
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
	} `yaml:"expected"`
	Fixture        any `yaml:"fixture"`         // reserved for fixture evaluation (M3)
	ExpectedResult any `yaml:"expected_result"` // reserved for fixture evaluation (M3)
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
		if c.Expected.Grade == ir.GradeExact {
			t.Fatalf("%s: exact needs fixture evaluation, which does not exist yet", file)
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

	res, err := prometheus.WriteRules([]ir.Asset{asset}, prometheus.Options{})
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

	groups, errs := rulefmt.Parse(res.RuleFile, false, model.LegacyValidation)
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
