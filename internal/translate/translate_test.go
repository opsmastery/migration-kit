package translate

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/lang"
	"github.com/opsmastery/migration-kit/internal/mapping"
	"github.com/opsmastery/migration-kit/mappings"
)

var fixed = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

func corpus(t *testing.T) ir.Snapshot {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "datadog", "snapshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s ir.Snapshot
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func shippedPacks(t *testing.T) *mapping.Set {
	t.Helper()
	set, err := mapping.Load(mappings.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func monitor(t *testing.T, id, query string) ir.Asset {
	t.Helper()
	expr, err := lang.ParseDatadogQuery(query)
	if err != nil {
		t.Fatal(err)
	}
	return ir.Asset{
		ID: "datadog-monitor-" + id, Kind: ir.KindMonitor, Title: "m" + id,
		Origin:  ir.Origin{Vendor: "datadog", ID: id},
		Queries: []ir.Query{{Language: "datadog-query", Text: query, Signal: ir.SignalMetrics, Expr: expr}},
		Grade:   ir.GradeApproximate,
		Notes:   []ir.Note{{Code: "QUERY_PARSED_UNVERIFIED", Message: "parsed"}},
	}
}

func snapshot(assets ...ir.Asset) ir.Snapshot {
	return ir.Snapshot{SchemaVersion: ir.SchemaVersion, Vendor: "datadog", ExtractedAt: fixed, Assets: assets}
}

func TestRunOnSyntheticCorpus(t *testing.T) {
	out, err := Run(corpus(t), Options{Mappings: shippedPacks(t), GeneratedAt: fixed, ToolVersion: "test"})
	if err != nil {
		t.Fatal(err)
	}
	c := out.Report.Coverage
	if c.Total < 200 || c.Total != len(out.Assets) {
		t.Errorf("coverage total %d, assets %d", c.Total, len(out.Assets))
	}
	for _, a := range out.Assets {
		if err := a.ValidateGraded(); err != nil {
			t.Error(err)
		}
	}
	// Every translated asset has a translation in the report; manual ones don't.
	for _, r := range out.Report.Rows {
		if (r.Translation == "") != (r.Grade == ir.GradeManual) {
			t.Errorf("%s: grade %s with translation %q", r.ID, r.Grade, r.Translation)
		}
	}
	// Host metrics in the corpus are applied from the host pack, so they
	// are not listed; app metrics are unknown.
	kinds := map[string]string{}
	for _, u := range out.Unmapped {
		kinds[u.Name] = u.Kind
	}
	if _, listed := kinds["system.cpu.user"]; listed || kinds["shop.queue.depth"] != "unmapped" {
		t.Errorf("unmapped kinds = %v", kinds)
	}
	if !strings.Contains(string(out.RuleFile), `system_cpu_utilization_ratio{state="user"} * 100`) {
		t.Error("the host pack's CPU entry was not applied")
	}
}

// Same snapshot and options, same bytes.
func TestRunIsDeterministic(t *testing.T) {
	opts := Options{Mappings: shippedPacks(t), GeneratedAt: fixed}
	a, err := Run(corpus(t), opts)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Run(corpus(t), opts)
	if err != nil {
		t.Fatal(err)
	}
	var ja, jb bytes.Buffer
	_ = a.Report.WriteJSON(&ja)
	_ = b.Report.WriteJSON(&jb)
	if !bytes.Equal(a.RuleFile, b.RuleFile) || !bytes.Equal(ja.Bytes(), jb.Bytes()) || !reflect.DeepEqual(a.Unmapped, b.Unmapped) {
		t.Error("two runs on the same input differ")
	}
}

// A simple mapping entry changes the metric name in the rule; a non-simple
// one is left sanitised and listed as needs_transform.
// Mapping entries are applied: a renamed gauge by name, a scaled one with
// its value converted back to the vendor's unit, so the 80% threshold
// keeps its meaning; an unknown metric stays unmapped.
func TestRunAppliesMappings(t *testing.T) {
	pack, err := mapping.Parse([]byte(`apiVersion: opsmk.dev/mapping/v1alpha1
kind: MappingPack
metadata:
  name: test-pack
  vendor: datadog
  sources:
    - {id: s, url: "https://example.test/doc"}
metrics:
  - {from: app.inflight, from_type: gauge, to: app.requests.inflight, to_type: gauge, unit: "{request}", sources: [s]}
  - {from: app.cpu.pct, from_type: gauge, to: app.cpu.utilization, to_type: gauge, unit: "1", scale: 0.01, sources: [s]}
`))
	if err != nil {
		t.Fatal(err)
	}
	set, err := mapping.NewSet(pack)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Run(snapshot(
		monitor(t, "1", "avg(last_5m):avg:app.inflight{*} > 10"),
		monitor(t, "2", "avg(last_5m):avg:app.cpu.pct{*} > 80"),
		monitor(t, "3", "avg(last_5m):avg:app.unknown{*} > 1"),
	), Options{Mappings: set, GeneratedAt: fixed})
	if err != nil {
		t.Fatal(err)
	}
	rules := string(out.RuleFile)
	for _, want := range []string{"avg(app_requests_inflight)", "avg(app_cpu_utilization_ratio * 100))[5m:1m]) > 80", "avg(app_unknown)"} {
		if !strings.Contains(rules, want) {
			t.Errorf("rule file lacks %s:\n%s", want, rules)
		}
	}
	want := []UnmappedMetric{
		{Name: "app.unknown", Kind: "unmapped", Assets: 1, AssetIDs: []string{"datadog-monitor-3"}},
	}
	if !reflect.DeepEqual(out.Unmapped, want) {
		t.Errorf("unmapped = %+v\nwant %+v", out.Unmapped, want)
	}
	// The mapped monitors carry METRIC_MAPPED, the unknown one
	// METRIC_NAME_UNMAPPED.
	for _, a := range out.Assets {
		has := false
		for _, n := range a.Notes {
			has = has || n.Code == "METRIC_NAME_UNMAPPED"
		}
		if has != (a.ID == "datadog-monitor-3") {
			t.Errorf("%s: METRIC_NAME_UNMAPPED present = %v", a.ID, has)
		}
	}
}

func TestRunSkipsOtherKinds(t *testing.T) {
	dash := ir.Asset{ID: "datadog-dashboard-x", Kind: ir.KindDashboard, Origin: ir.Origin{Vendor: "datadog", ID: "x"},
		Grade: ir.GradeExact, Panels: []ir.Panel{{Type: ir.PanelText, Text: "hello", Grade: ir.GradeExact}}}
	route := ir.Asset{ID: "datadog-route-y", Kind: ir.KindRoute, Origin: ir.Origin{Vendor: "datadog", ID: "y"}}
	out, err := Run(snapshot(monitor(t, "1", "avg(last_5m):avg:a{*} > 1"), dash, route), Options{GeneratedAt: fixed, Dashboards: DashboardsBoth})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Skipped) != 1 || out.Skipped[0].Kind != ir.KindRoute || out.Skipped[0].Reason == "" {
		t.Errorf("skipped = %+v", out.Skipped)
	}
	if out.Report.Coverage.Total != 2 || len(out.Dashboards) != 1 {
		t.Errorf("report covers %d assets, %d dashboards; want 2 and 1", out.Report.Coverage.Total, len(out.Dashboards))
	}
	d := out.Dashboards[0]
	if d.PersesFile != "perses/opsmk-datadog-x.json" || d.GrafanaFile != "grafana/opsmk-datadog-x.json" || d.Asset.Grade != ir.GradeExact {
		t.Errorf("dashboard = %s %s %s", d.PersesFile, d.GrafanaFile, d.Asset.Grade)
	}
}

// Perses is the default dashboard format (ADR 0008); Grafana only when asked.
func TestRunDashboardFormats(t *testing.T) {
	dash := ir.Asset{ID: "datadog-dashboard-x", Kind: ir.KindDashboard, Origin: ir.Origin{Vendor: "datadog", ID: "x"},
		Grade: ir.GradeExact, Panels: []ir.Panel{{Type: ir.PanelText, Text: "hello", Grade: ir.GradeExact}}}
	for format, want := range map[string][2]string{
		"":                {"perses/opsmk-datadog-x.json", ""},
		DashboardsPerses:  {"perses/opsmk-datadog-x.json", ""},
		DashboardsGrafana: {"", "grafana/opsmk-datadog-x.json"},
		DashboardsBoth:    {"perses/opsmk-datadog-x.json", "grafana/opsmk-datadog-x.json"},
	} {
		out, err := Run(snapshot(dash), Options{GeneratedAt: fixed, Dashboards: format})
		if err != nil {
			t.Fatalf("%q: %v", format, err)
		}
		d := out.Dashboards[0]
		if d.PersesFile != want[0] || d.GrafanaFile != want[1] || (d.Perses == nil) != (want[0] == "") || (d.Grafana == nil) != (want[1] == "") {
			t.Errorf("%q: perses %q (%d bytes), grafana %q (%d bytes)", format, d.PersesFile, len(d.Perses), d.GrafanaFile, len(d.Grafana))
		}
		for _, r := range out.Report.Rows {
			if r.ID == dash.ID && r.Translation != strings.Trim(want[0]+", "+want[1], ", ") {
				t.Errorf("%q: report translation %q", format, r.Translation)
			}
		}
	}
	if _, err := Run(snapshot(dash), Options{GeneratedAt: fixed, Dashboards: "html"}); err == nil {
		t.Error("an unknown dashboard format was accepted")
	}
}

// A snapshot with only dashboards translates without a rule file.
func TestRunDashboardsOnly(t *testing.T) {
	dash := ir.Asset{ID: "datadog-dashboard-x", Kind: ir.KindDashboard, Origin: ir.Origin{Vendor: "datadog", ID: "x"},
		Grade: ir.GradeExact, Panels: []ir.Panel{{Type: ir.PanelText, Text: "hello", Grade: ir.GradeExact}}}
	out, err := Run(snapshot(dash), Options{GeneratedAt: fixed})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.RuleFile) != 0 || len(out.Dashboards) != 1 {
		t.Errorf("rule file %d bytes, %d dashboards", len(out.RuleFile), len(out.Dashboards))
	}
}

func TestRunRejects(t *testing.T) {
	other := snapshot(monitor(t, "1", "avg(last_5m):avg:a{*} > 1"))
	other.Vendor = "newrelic"
	noMonitors := snapshot(ir.Asset{ID: "r", Kind: ir.KindRoute, Origin: ir.Origin{Vendor: "datadog"}})
	badVersion := snapshot(monitor(t, "1", "avg(last_5m):avg:a{*} > 1"))
	badVersion.SchemaVersion = "v0"
	for name, tc := range map[string]struct {
		snap ir.Snapshot
		opts Options
		want string
	}{
		"other vendor":   {other, Options{}, "not supported"},
		"no monitors":    {noMonitors, Options{}, "no monitors, dashboards or SLOs"},
		"schema version": {badVersion, Options{}, "schema version"},
		"bad strategy":   {snapshot(monitor(t, "1", "avg(last_5m):avg:a{*} > 1")), Options{Strategy: "Nope"}, "strategy"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Run(tc.snap, tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

// SLOs translate to OpenSLO files, one per time window; a manual SLO is
// reported without a file, and its queries count for the unmapped list.
func TestRunSLOs(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "datadog", "slos-snapshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	var snap ir.Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	out, err := Run(snap, Options{GeneratedAt: fixed})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Skipped) != 0 || out.Report.Coverage.Total != len(snap.Assets) {
		t.Errorf("skipped %+v, report covers %d of %d", out.Skipped, out.Report.Coverage.Total, len(snap.Assets))
	}
	// 22 metric SLOs, one window each, plus the checkout SLO's second.
	if len(out.SLOs) != 23 {
		t.Errorf("%d OpenSLO files, want 23", len(out.SLOs))
	}
	for _, f := range out.SLOs {
		if !strings.HasPrefix(f.File, "openslo/") || !strings.HasSuffix(f.File, ".yaml") || len(f.YAML) == 0 {
			t.Errorf("file %q (%d bytes)", f.File, len(f.YAML))
		}
	}
	for _, r := range out.Report.Rows {
		if (r.Grade == ir.GradeManual) != (r.Translation == "") {
			t.Errorf("%s: grade %s, translation %q", r.ID, r.Grade, r.Translation)
		}
	}
	if len(out.Unmapped) == 0 {
		t.Error("SLO metrics are missing from the unmapped list")
	}
}

// SLO ids that differ only in case or punctuation get distinct files (a
// hash in the name). Two assets with the same source id would share one:
// the later in asset-id order is manual with a note, whatever the
// snapshot order, and the run goes on.
func TestRunSLOFileCollision(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "datadog", "slos-snapshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	var snap ir.Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	a, b := snap.Assets[3], snap.Assets[3]
	a.ID, a.Origin.ID = "datadog-slo-Foo_Bar", "Foo_Bar"
	b.ID, b.Origin.ID = "datadog-slo-foo-bar", "foo-bar"
	snap.Assets = []ir.Asset{a, b}
	out, err := Run(snap, Options{GeneratedAt: fixed})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.SLOs) != 2 || out.SLOs[0].File == out.SLOs[1].File {
		t.Fatalf("files = %v, %v", out.SLOs[0].File, out.SLOs[len(out.SLOs)-1].File)
	}

	first, second := snap.Assets[0], snap.Assets[0]
	second.ID = "datadog-slo-Foo_Bar-copy" // same source id, sorts after
	snap.Assets = []ir.Asset{second, first}
	out, err = Run(snap, Options{GeneratedAt: fixed})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.SLOs) != 1 || out.SLOs[0].AssetID != first.ID {
		t.Fatalf("files = %d, written for %s", len(out.SLOs), out.SLOs[0].AssetID)
	}
	for _, x := range out.Assets {
		if x.ID != second.ID {
			continue
		}
		if x.Grade != ir.GradeManual || x.Notes[len(x.Notes)-1].Code != "SLO_FILE_COLLISION" {
			t.Errorf("copy: grade %s, notes %+v", x.Grade, x.Notes)
		}
	}
}
