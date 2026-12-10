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
	if mon.Total != 240 || mon.Approximate != 216 || mon.Manual != 24 {
		t.Errorf("monitors = %+v", mon)
	}
	if dash.Total != 45 || dash.Approximate != 41 || dash.Manual != 4 {
		t.Errorf("dashboards = %+v", dash)
	}
	if a.Panels.Total != 190 {
		t.Errorf("panels = %+v", a.Panels)
	}
	want := 216*0.25 + 24*1 + float64(a.Panels.Approximate)*0.1 + float64(a.Panels.Manual)*0.5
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
