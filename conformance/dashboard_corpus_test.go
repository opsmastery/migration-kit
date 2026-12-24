package conformance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/mapping"
	"github.com/opsmastery/migration-kit/internal/translate"
	"github.com/opsmastery/migration-kit/mappings"
)

// Expected results for the dashboard corpus (testdata/datadog/
// dashboards-snapshot.json: the 5 prototype-estate dashboards and 40
// generated ones). A change here is a change in translation behaviour:
// review it, then update these numbers in the same pull request.
const (
	dashCorpus      = 45
	dashApproximate = 41
	dashManual      = 4
	panelExact      = 16
	// Perses queries log panels in Loki: the prototype "Logs and traces"
	// dashboard's log list and two log panels are approximate; its span
	// panel stays text.
	panelApprox = 157
	panelManual = 17
	// With Grafana only, span panels query Tempo too: the span panel is
	// approximate as well.
	grafanaPanelApprox = 158
	grafanaPanelManual = 16
	grafanaApproximate = 41
	grafanaManual      = 4
)

// TestDashboardCorpus runs the dashboard pipeline (built-in mapping packs,
// PromQL writer, Grafana and Perses writers, fidelity report) over the
// dashboard corpus.
func TestDashboardCorpus(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "testdata", "datadog", "dashboards-snapshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	var snap ir.Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	set, err := mapping.Load(mappings.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	out, err := translate.Run(snap, translate.Options{Mappings: set, GeneratedAt: time.Unix(0, 0), Dashboards: translate.DashboardsBoth})
	if err != nil {
		t.Fatal(err)
	}
	c := out.Report.Coverage
	if c.Total != dashCorpus || c.Approximate != dashApproximate || c.Manual != dashManual || len(out.RuleFile) != 0 {
		t.Errorf("coverage = %+v, want %d dashboards: %d approximate, %d manual", c, dashCorpus, dashApproximate, dashManual)
	}
	panels := map[ir.Grade]int{}
	var walk func([]ir.Panel)
	walk = func(ps []ir.Panel) {
		for _, p := range ps {
			if p.Type == ir.PanelGroup {
				walk(p.Panels)
				continue
			}
			panels[p.Grade]++
		}
	}
	for _, d := range out.Dashboards {
		if err := d.Asset.ValidateGraded(); err != nil {
			t.Error(err)
		}
		walk(d.Asset.Panels)
		for _, b := range [][]byte{d.Grafana, d.Perses} {
			if !json.Valid(b) {
				t.Errorf("%s: invalid JSON", d.Asset.ID)
			}
		}
	}
	if panels[ir.GradeExact] != panelExact || panels[ir.GradeApproximate] != panelApprox || panels[ir.GradeManual] != panelManual {
		t.Errorf("panel grades = %v, want exact %d, approximate %d, manual %d", panels, panelExact, panelApprox, panelManual)
	}
}

// TestDashboardCorpusGrafana is the corpus written for Grafana only, where
// panels that read logs or spans are translated to LogQL and TraceQL.
func TestDashboardCorpusGrafana(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "testdata", "datadog", "dashboards-snapshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	var snap ir.Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	set, err := mapping.Load(mappings.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	out, err := translate.Run(snap, translate.Options{Mappings: set, GeneratedAt: time.Unix(0, 0), Dashboards: translate.DashboardsGrafana})
	if err != nil {
		t.Fatal(err)
	}
	c := out.Report.Coverage
	if c.Total != dashCorpus || c.Approximate != grafanaApproximate || c.Manual != grafanaManual {
		t.Errorf("coverage = %+v, want %d approximate, %d manual", c, grafanaApproximate, grafanaManual)
	}
	panels := map[ir.Grade]int{}
	var walk func([]ir.Panel)
	walk = func(ps []ir.Panel) {
		for _, p := range ps {
			if p.Type == ir.PanelGroup {
				walk(p.Panels)
				continue
			}
			panels[p.Grade]++
		}
	}
	for _, d := range out.Dashboards {
		walk(d.Asset.Panels)
	}
	if panels[ir.GradeExact] != panelExact || panels[ir.GradeApproximate] != grafanaPanelApprox || panels[ir.GradeManual] != grafanaPanelManual {
		t.Errorf("panel grades = %v, want exact %d, approximate %d, manual %d", panels, panelExact, grafanaPanelApprox, grafanaPanelManual)
	}
}
