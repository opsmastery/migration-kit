package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrune(t *testing.T) {
	snap := filepath.Join("..", "..", "testdata", "datadog", "dashboards-snapshot.json")
	usage := filepath.Join("..", "..", "testdata", "datadog", "estate", "usage.csv")
	dir := t.TempDir()
	outFile := filepath.Join(dir, "pruned.json")
	out, err := runCLI(t, "prune", "-i", snap, "--usage", usage, "--now", "2026-12-09", "-o", outFile)
	if err != nil {
		t.Fatal(err, out)
	}
	if !strings.Contains(out, "1 proposed for retirement") || !strings.Contains(out, "OTel Demo: Infrastructure") {
		t.Errorf("output:\n%s", out)
	}
	data, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Assets []struct {
			Title string `json:"title"`
			Grade string `json:"grade"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	retired := 0
	for _, a := range s.Assets {
		if a.Grade == "retire" {
			retired++
		}
	}
	if retired != 1 {
		t.Errorf("%d retired assets, want 1", retired)
	}
	// Translate reports the retired dashboard and does not write it.
	tdir := filepath.Join(dir, "out")
	out, err = runCLI(t, "translate", "-i", outFile, "-o", tdir)
	if err != nil {
		t.Fatal(err, out)
	}
	if _, err := os.Stat(filepath.Join(tdir, "perses")); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Join(tdir, "perses"))
	if len(entries) != 44 {
		t.Errorf("%d perses dashboards, want 44", len(entries))
	}
}

// A monitor that a kept SLO is computed from stays, even when it is idle;
// a dashboard nobody opens retires with the monitor only it shows.
func TestPruneKeepsDependencies(t *testing.T) {
	asset := func(kind, id string, deps ...string) map[string]any {
		a := map[string]any{"id": "datadog-" + kind + "-" + id, "kind": kind, "title": kind + " " + id,
			"origin": map[string]any{"vendor": "datadog", "id": id}}
		if len(deps) > 0 {
			a["dependsOn"] = deps
		}
		return a
	}
	snap := func(recorded bool) string {
		s := map[string]any{"schemaVersion": "opsmk.dev/ir/v1alpha1", "vendor": "datadog", "extractedAt": "2026-12-01T00:00:00Z",
			"dependenciesRecorded": recorded,
			"assets": []any{
				asset("slo", "s1", "datadog-monitor-1"),
				asset("monitor", "1"),
				asset("dashboard", "d1", "datadog-monitor-2"),
				asset("monitor", "2"),
			}}
		data, _ := json.Marshal(s)
		p := filepath.Join(t.TempDir(), "snap.json")
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	usage := filepath.Join(t.TempDir(), "usage.csv")
	if err := os.WriteFile(usage, []byte("kind,id,last_used\nslo,s1,2026-12-08\nmonitor,1,2026-01-01\ndashboard,d1,2026-01-01\nmonitor,2,2026-01-01\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runCLI(t, "prune", "-i", snap(true), "--usage", usage, "--now", "2026-12-09", "-o", filepath.Join(t.TempDir(), "p.json"))
	if err != nil {
		t.Fatal(err, out)
	}
	for _, want := range []string{"2 proposed for retirement", "datadog-dashboard-d1", "datadog-monitor-2",
		"1 kept because an asset that stays uses them:", `datadog-monitor-1 "monitor 1": used by datadog-slo-s1`} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Warning") {
		t.Errorf("unexpected warning:\n%s", out)
	}
	out, err = runCLI(t, "prune", "-i", snap(false), "--usage", usage, "--now", "2026-12-09", "-o", filepath.Join(t.TempDir(), "q.json"))
	if err != nil {
		t.Fatal(err, out)
	}
	if !strings.Contains(out, "does not record which assets use which") {
		t.Errorf("no warning for an old snapshot:\n%s", out)
	}
}
