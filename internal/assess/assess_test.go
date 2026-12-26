package assess

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/prune"
)

func load(t *testing.T, name string) ir.Snapshot {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "datadog", name))
	if err != nil {
		t.Fatal(err)
	}
	var s ir.Snapshot
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// The plan's gate: assess runs on the synthetic estate (240 monitors and 45
// dashboards) in under a minute.
func TestSyntheticEstate(t *testing.T) {
	snap := load(t, "snapshot.json")
	snap.Assets = append(snap.Assets, load(t, "dashboards-snapshot.json").Assets...)
	start := time.Now()
	a, err := Run(snap, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > time.Minute {
		t.Errorf("took %v, gate is 1 minute", d)
	}
	if a.Assets != 285 || len(a.Kinds) != 2 {
		t.Fatalf("assets %d, kinds %+v", a.Assets, a.Kinds)
	}
	mon, dash := a.Kinds[0], a.Kinds[1]
	if mon.Total != 240 || mon.Approximate != 219 || mon.Manual != 21 {
		t.Errorf("monitors = %+v", mon)
	}
	if dash.Total != 45 || dash.Approximate != 41 || dash.Manual != 4 {
		t.Errorf("dashboards = %+v", dash)
	}
	if a.Panels.Total != 190 {
		t.Errorf("panels = %+v", a.Panels)
	}
	want := 219*0.25 + 21*1 + float64(a.Panels.Approximate)*0.1 + float64(a.Panels.Manual)*0.5
	if diff := a.EffortHours - want; diff > 1e-9 || diff < -1e-9 {
		t.Errorf("effort = %v, want %v", a.EffortHours, want)
	}
	if a.UsageEvidence || len(a.Retire) != 0 {
		t.Error("retired assets without usage evidence")
	}
	var buf bytes.Buffer
	if err := a.WriteText(&buf); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"Estate: 285 datadog assets", "(panels)", "Effort estimate:", "no usage evidence"} {
		if !strings.Contains(buf.String(), s) {
			t.Errorf("text lacks %q:\n%s", s, buf.String())
		}
	}
}

// With the estate's usage export, idle assets are retired and left out of
// the translation counts and the estimate; a manual SLO (here one with no
// query) counts as rebuild work.
func TestRetireWithUsage(t *testing.T) {
	snap := ir.Snapshot{SchemaVersion: ir.SchemaVersion, Vendor: "datadog", ExtractedAt: time.Unix(0, 0)}
	snap.Assets = load(t, "dashboards-snapshot.json").Assets[:5] // the estate dashboards
	snap.Assets = append(snap.Assets, ir.Asset{ID: "datadog-slo-x", Kind: ir.KindSLO, Origin: ir.Origin{Vendor: "datadog", ID: "x"}})
	f, err := os.Open(filepath.Join("..", "..", "testdata", "datadog", "estate", "usage.csv"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	u, err := prune.ReadUsage(f, "datadog")
	if err != nil {
		t.Fatal(err)
	}
	a, err := Run(snap, Options{Usage: u, Now: time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	// otd-inf-004 was last used 2026-06-01: more than 90 days before.
	if len(a.Retire) != 1 || a.Retire[0].AssetID != "datadog-dashboard-otd-inf-004" {
		t.Fatalf("retire = %+v", a.Retire)
	}
	dash := a.Kinds[0]
	if dash.Total != 5 || dash.Retire != 1 || dash.Approximate+dash.Manual != 4 {
		t.Errorf("dashboards = %+v", dash)
	}
	if slo := a.Kinds[1]; slo.Kind != ir.KindSLO || slo.Manual != 1 || slo.NotTranslated != 0 {
		t.Errorf("slo = %+v", slo)
	}
	found := false
	for _, l := range a.Effort {
		found = found || (l.What == "Rebuild manual SLOs" && l.Count == 1)
	}
	if !found {
		t.Errorf("effort = %+v", a.Effort)
	}
	if _, err := Run(snap, Options{Usage: u}); err == nil {
		t.Error("usage without a reference time accepted")
	}
}

// A snapshot of SLOs alone is translated: approximate SLOs are review
// work, manual ones rebuild work.
func TestSLOsOnly(t *testing.T) {
	snap := load(t, "slos-snapshot.json")
	a, err := Run(snap, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Kinds) != 1 || a.Kinds[0].Approximate != 22 || a.Kinds[0].Manual != 1 || a.Kinds[0].NotTranslated != 0 {
		t.Fatalf("kinds = %+v", a.Kinds)
	}
	lines := map[string]int{}
	for _, l := range a.Effort {
		lines[l.What] = l.Count
	}
	if lines["Review approximate SLOs"] != 22 || lines["Rebuild manual SLOs"] != 1 {
		t.Errorf("effort = %+v", a.Effort)
	}
}

func loadDynatrace(t *testing.T) ir.Snapshot {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "dynatrace", "snapshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s ir.Snapshot
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// OMK-DT-5's gate: assess runs on the recorded Dynatrace snapshot. Nothing
// is translated, so the grades are the reader's: every asset manual.
func TestDynatraceSnapshot(t *testing.T) {
	a, err := Run(loadDynatrace(t), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if a.Assets != 4 || a.GradesFrom != "snapshot" || a.AutoShare != 0 || a.Notebooks != 1 || len(a.Kinds) != 3 {
		t.Fatalf("assessment = %+v", a)
	}
	for i, want := range []KindSummary{
		{Kind: ir.KindMonitor, Grades: Grades{Total: 1, Manual: 1}},
		{Kind: ir.KindDashboard, Grades: Grades{Total: 2, Manual: 2}},
		{Kind: ir.KindSLO, Grades: Grades{Total: 1, Manual: 1}},
	} {
		if a.Kinds[i] != want {
			t.Errorf("kind %d = %+v, want %+v", i, a.Kinds[i], want)
		}
	}
	if a.Panels != (Grades{Total: 3, Manual: 3}) {
		t.Errorf("panels = %+v", a.Panels)
	}
	// Ready-made documents are counted apart, never as assets.
	var readyMade int
	for _, l := range a.LeftOut {
		if l.What == "ready-made documents" {
			readyMade = l.Count
		}
	}
	if !a.LeftOutRecorded || readyMade != 4 {
		t.Errorf("left out = %+v (recorded %v)", a.LeftOut, a.LeftOutRecorded)
	}
	if strings.Join(a.NotRead, "; ") != "classic dashboards; metric events; classic SLOs; Managed clusters" {
		t.Errorf("not read = %v", a.NotRead)
	}
	if len(a.ParityLimited) != 0 {
		t.Errorf("parity limited = %+v: the seeded estate reads no OneAgent key", a.ParityLimited)
	}
	if a.EffortHours != 3.5 {
		t.Errorf("effort = %v", a.EffortHours)
	}
	var b bytes.Buffer
	if err := a.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		"Estate: 4 dynatrace assets",
		"Notebooks among the dashboards: 1.",
		"Translated automatically: none.",
		"Left out: 4 ready-made documents",
		"Not read: classic dashboards, metric events, classic SLOs, Managed clusters.",
		"Parity: no asset reads a key a OneAgent produces",
	} {
		if !strings.Contains(b.String(), s) {
			t.Errorf("text lacks %q:\n%s", s, b.String())
		}
	}
	if strings.Contains(b.String(), "Metric names:") {
		t.Errorf("text reports metric mappings for a source that is not translated:\n%s", b.String())
	}
}

// An asset that reads a key a OneAgent produces is listed as parity
// limited. Synthetic: the recorded tenant had no OneAgent host, so the
// rule is tested on key names.
func TestDynatraceParityLimited(t *testing.T) {
	snap := loadDynatrace(t)
	snap.Assets = append(snap.Assets, ir.Asset{
		ID: "dynatrace-dashboard-synthetic-oneagent", Kind: ir.KindDashboard, Title: "Hosts (synthetic)",
		Origin: ir.Origin{Vendor: "dynatrace", ID: "synthetic-oneagent"}, Grade: ir.GradeManual,
		Panels: []ir.Panel{{Title: "CPU", Type: ir.PanelTimeseries, Queries: []ir.PanelQuery{
			{Name: "a", Query: ir.Query{Language: "dql", Text: "timeseries avg(dt.host.cpu.usage)",
				Reads: &ir.Reads{Metrics: []ir.MetricRead{{Key: "dt.host.cpu.usage"}}}}},
			{Name: "b", Query: ir.Query{Language: "dynatrace-selector", Text: "builtin:host.mem.usage:avg",
				Reads: &ir.Reads{Metrics: []ir.MetricRead{{Key: "builtin:host.mem.usage"}}}}},
			{Name: "c", Query: ir.Query{Language: "dql", Text: "timeseries sum(app.requests)",
				Reads: &ir.Reads{Metrics: []ir.MetricRead{{Key: "app.requests"}}}}},
		}}},
	})
	a, err := Run(snap, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.ParityLimited) != 1 || a.ParityLimited[0].AssetID != "dynatrace-dashboard-synthetic-oneagent" ||
		strings.Join(a.ParityLimited[0].Keys, " ") != "builtin:host.mem.usage dt.host.cpu.usage" {
		t.Fatalf("parity limited = %+v", a.ParityLimited)
	}
	var b bytes.Buffer
	if err := a.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), `Parity limited: 1 asset(s)`) || !strings.Contains(b.String(), `dashboard "Hosts (synthetic)": builtin:host.mem.usage, dt.host.cpu.usage`) {
		t.Errorf("text:\n%s", b.String())
	}
}

// OMK-DT-5's gate: an asset with no usage row is never retired. Only the
// Dashboard has a row here; the detector, the SLO and the Notebook have
// none, and stay however far the reference date moves.
func TestDynatraceNoUsageRowNeverRetired(t *testing.T) {
	snap := loadDynatrace(t)
	usage, err := prune.ReadUsage(strings.NewReader(
		"kind,id,last_used,source\ndashboard,00000000-0000-4000-8000-000000000002,2026-12-20T03:46:09Z,dynatrace:query-log-view\n"), "dynatrace")
	if err != nil {
		t.Fatal(err)
	}
	a, err := Run(snap, Options{Usage: usage, Now: time.Date(2036, 1, 1, 0, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Retire) != 1 || a.Retire[0].AssetID != "dynatrace-dashboard-00000000-0000-4000-8000-000000000002" {
		t.Fatalf("retire = %+v", a.Retire)
	}
	// With no rows at all, nothing is retired.
	empty, err := prune.ReadUsage(strings.NewReader("kind,id,last_used,source\n"), "dynatrace")
	if err != nil {
		t.Fatal(err)
	}
	a, err = Run(snap, Options{Usage: empty, Now: time.Date(2036, 1, 1, 0, 0, 0, 0, time.UTC)})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Retire) != 0 {
		t.Errorf("retired with no usage row: %+v", a.Retire)
	}
}

// A snapshot written before the reader counted what it left out says so,
// instead of reading as "nothing was left out".
func TestDynatraceLeftOutNotRecorded(t *testing.T) {
	snap := loadDynatrace(t)
	snap.LeftOut = nil
	a, err := Run(snap, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := a.WriteText(&b); err != nil {
		t.Fatal(err)
	}
	if a.LeftOutRecorded || !strings.Contains(b.String(), "Left out: not recorded in this snapshot.") {
		t.Errorf("recorded %v:\n%s", a.LeftOutRecorded, b.String())
	}
}
