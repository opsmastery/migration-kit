package conformance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/mapping"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
	"github.com/opsmastery/migration-kit/internal/translate"
	"github.com/opsmastery/migration-kit/mappings"
)

// Expected grade counts for the synthetic corpus (testdata/datadog). A change
// here is a change in translation behaviour: review it, then update these
// numbers in the same pull request.
const (
	corpusMonitors    = 240
	corpusApproximate = 219 // 216 metric monitors, 3 log monitors to LogQL
	corpusManual      = 21
)

// TestSyntheticCorpus runs the whole M1 pipeline (snapshot, built-in mapping
// packs, PromQL writer, fidelity report) over the synthetic monitor corpus.
func TestSyntheticCorpus(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "testdata", "datadog", "snapshot.json"))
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
	out, err := translate.Run(snap, translate.Options{Mappings: set, GeneratedAt: time.Unix(0, 0)})
	if err != nil {
		t.Fatal(err)
	}

	c := out.Report.Coverage
	if c.Total != corpusMonitors || c.Exact != 0 || c.Approximate != corpusApproximate || c.Manual != corpusManual {
		t.Errorf("coverage = %+v, want %d monitors: 0 exact, %d approximate, %d manual",
			c, corpusMonitors, corpusApproximate, corpusManual)
	}
	for _, a := range out.Assets {
		if err := a.ValidateGraded(); err != nil {
			t.Error(err)
		}
	}

	groups, errs := prometheus.ParseRuleFile(out.RuleFile)
	if len(errs) > 0 {
		t.Fatalf("rule file invalid: %v", errs)
	}
	alerts := map[string]bool{}
	for _, r := range groups.Groups[0].Rules {
		if alerts[r.Alert] {
			t.Errorf("duplicate alert name %s", r.Alert)
		}
		alerts[r.Alert] = true
		if _, err := prometheus.ParsePromQL(r.Expr); err != nil {
			t.Errorf("%s: %v", r.Alert, err)
		}
	}
	if len(out.Report.Rows) != corpusMonitors {
		t.Errorf("report has %d rows", len(out.Report.Rows))
	}
}
