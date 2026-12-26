package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opsmastery/migration-kit/internal/ir"
)

var dynatraceSnapshot = filepath.Join("..", "..", "testdata", "dynatrace", "snapshot.json")

// oneAgentSnapshot writes the recorded Dynatrace snapshot plus one
// synthetic dashboard that reads keys a OneAgent produces. Synthetic: the
// recorded tenant had no OneAgent host.
func oneAgentSnapshot(t *testing.T) string {
	t.Helper()
	snap, err := readSnapshot(dynatraceSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	snap.Assets = append(snap.Assets, ir.Asset{
		ID: "dynatrace-dashboard-synthetic-oneagent", Kind: ir.KindDashboard, Title: "Hosts (synthetic)",
		Origin: ir.Origin{Vendor: "dynatrace", ID: "synthetic-oneagent"}, Grade: ir.GradeManual,
		Panels: []ir.Panel{
			{Title: "CPU", Type: ir.PanelTimeseries, Queries: []ir.PanelQuery{{Name: "a", Query: ir.Query{Language: "dql",
				Text: "timeseries avg(dt.host.cpu.usage), by: {dt.entity.host}", Reads: &ir.Reads{Metrics: []ir.MetricRead{{Key: "dt.host.cpu.usage"}}}}}}},
			{Title: "Memory", Type: ir.PanelTimeseries, Queries: []ir.PanelQuery{{Name: "a", Query: ir.Query{Language: "dynatrace-selector",
				Text: "builtin:host.mem.usage:avg", Reads: &ir.Reads{Metrics: []ir.MetricRead{{Key: "builtin:host.mem.usage"}}}}}}},
			{Title: "Unread", Type: ir.PanelTimeseries, Queries: []ir.PanelQuery{{Name: "a", Query: ir.Query{Language: "dql",
				Text: "fetch logs | summarize count()", Reads: &ir.Reads{Tables: []string{"logs"}, Assumed: true}}}}},
		},
	})
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "snapshot.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// OMK-DT-5's gate: assess runs on the fixture snapshot.
func TestAssessDynatrace(t *testing.T) {
	out, err := runCLI(t, "assess", "-i", dynatraceSnapshot)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, s := range []string{
		"Estate: 4 dynatrace assets",
		"Left out: 4 ready-made documents",
		"Not read: classic dashboards, metric events, classic SLOs, Managed clusters.",
		"Retire: no usage evidence given",
		"Effort estimate: 3.5 hours",
	} {
		if !strings.Contains(out, s) {
			t.Errorf("output lacks %q:\n%s", s, out)
		}
	}

	// A usage file with a row for the Dashboard only: it is the one asset
	// that can be retired. The detector, the SLO and the Notebook have no
	// row and are never retired.
	usage := filepath.Join(t.TempDir(), "usage.csv")
	if err := os.WriteFile(usage, []byte("kind,id,last_used,source\ndashboard,00000000-0000-4000-8000-000000000002,2026-12-20T03:46:09Z,dynatrace:query-log-view\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = runCLI(t, "assess", "-i", dynatraceSnapshot, "--usage", usage, "--now", "2027-06-01", "--format", "json")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var a struct {
		GradesFrom string `json:"gradesFrom"`
		Retire     []struct {
			AssetID string `json:"assetId"`
		} `json:"retire"`
	}
	if err := json.Unmarshal([]byte(out), &a); err != nil {
		t.Fatal(err)
	}
	if a.GradesFrom != "snapshot" || len(a.Retire) != 1 || a.Retire[0].AssetID != "dynatrace-dashboard-00000000-0000-4000-8000-000000000002" {
		t.Errorf("assessment = %+v", a)
	}
	// Another vendor's usage file is refused, as in prune.
	other := filepath.Join(t.TempDir(), "dd.csv")
	if err := os.WriteFile(other, []byte("kind,id,last_used,source\ndashboard,abc,2026-12-20T03:46:09Z,datadog:audit-view\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := runCLI(t, "assess", "-i", dynatraceSnapshot, "--usage", other, "--now", "2027-06-01"); err == nil {
		t.Errorf("a datadog usage file was accepted:\n%s", out)
	}

	out, err = runCLI(t, "assess", "-i", oneAgentSnapshot(t))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, `Parity limited: 1 asset(s)`) || !strings.Contains(out, "builtin:host.mem.usage, dt.host.cpu.usage") {
		t.Errorf("output:\n%s", out)
	}
}

// OMK-DT-5's gate: a parity run on an estate fed by OneAgent reports
// limited, not pass. Nothing is queried, so no backend and no --open.
func TestParityPanelsDynatrace(t *testing.T) {
	jsonOut := filepath.Join(t.TempDir(), "panels.json")
	out, err := runCLI(t, "parity", "panels", "-i", oneAgentSnapshot(t), "--json", jsonOut)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "0 pass, 0 fail, 2 limited, 4 unproven of 6 panel queries. Nothing was queried.") {
		t.Errorf("summary:\n%s", out)
	}
	data, err := os.ReadFile(jsonOut)
	if err != nil {
		t.Fatal(err)
	}
	var rep PanelsReport
	if err := json.Unmarshal(data, &rep); err != nil {
		t.Fatal(err)
	}
	if rep.SchemaVersion != ParitySchema || rep.Status != "unproven" || len(rep.Panels) != 6 {
		t.Fatalf("report = %+v", rep)
	}
	got := map[string]string{}
	for _, p := range rep.Panels {
		if p.Result.Status == "pass" {
			t.Errorf("%s / %s passed", p.Dashboard, p.Panel)
		}
		if p.DQL == "" || p.Result.Reason == "" {
			t.Errorf("%s / %s has no query or no reason", p.Dashboard, p.Panel)
		}
		got[p.Panel] = string(p.Result.Status)
		if p.Panel == "Unread" && !strings.Contains(p.Result.Reason, "may also read OneAgent keys") {
			t.Errorf("an assumed reading does not say so: %s", p.Result.Reason)
		}
	}
	for panel, want := range map[string]string{"CPU": "limited", "Memory": "limited", "Unread": "unproven", "Checkout requests": "unproven"} {
		if got[panel] != want {
			t.Errorf("panel %s = %q, want %q", panel, got[panel], want)
		}
	}

	// Only the OneAgent dashboard: every query but the assumed one is
	// limited, and the run is still not a pass.
	out, err = runCLI(t, "parity", "panels", "-i", oneAgentSnapshot(t), "--dashboard", "synthetic-oneagent")
	if err != nil || !strings.Contains(out, "2 limited, 1 unproven of 3") {
		t.Errorf("%v\n%s", err, out)
	}

	// The recorded tenant reads no OneAgent key: all unproven.
	out, err = runCLI(t, "parity", "panels", "-i", dynatraceSnapshot)
	if err != nil || !strings.Contains(out, "0 limited, 3 unproven of 3") {
		t.Errorf("%v\n%s", err, out)
	}
}

// A Datadog snapshot still needs --open.
func TestParityPanelsDatadogNeedsOpen(t *testing.T) {
	snap := filepath.Join("..", "..", "testdata", "datadog", "dashboards-snapshot.json")
	if out, err := runCLI(t, "parity", "panels", "-i", snap); err == nil || !strings.Contains(err.Error(), `"open" not set`) {
		t.Errorf("err = %v\n%s", err, out)
	}
}
