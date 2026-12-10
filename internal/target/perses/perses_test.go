package perses

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

var update = flag.Bool("update", false, "rewrite golden files")

func corpus(t *testing.T) []ir.Asset {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "datadog", "dashboards-snapshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	var snap ir.Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	return snap.Assets
}

func TestGolden(t *testing.T) {
	for _, a := range corpus(t) {
		if a.Origin.ID != "otd-ovr-001" && a.Origin.ID != "syn-000" {
			continue
		}
		res, err := WriteDashboard(a, prometheus.Options{}, Options{})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join("testdata", a.Origin.ID+".json")
		if *update {
			if err := os.WriteFile(path, res.JSON, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%v (run go test -update)", err)
		}
		if !bytes.Equal(res.JSON, want) {
			t.Errorf("%s is out of date (run go test ./internal/target/perses -update and review the diff)", path)
		}
	}
}

// Structural checks percli lint also makes, so CI catches them without
// percli: every layout reference resolves, every panel is laid out once,
// names are valid, plugin kinds are known, and the PromQL parses.
func TestCorpusInvariants(t *testing.T) {
	known := map[string]bool{"Markdown": true}
	for _, k := range chartPlugins {
		known[k] = true
	}
	names := map[string]bool{}
	for _, a := range corpus(t) {
		res, err := WriteDashboard(a, prometheus.Options{}, Options{Project: "lab"})
		if err != nil {
			t.Fatalf("%s: %v", a.ID, err)
		}
		var d dashboard
		if err := json.Unmarshal(res.JSON, &d); err != nil {
			t.Fatal(err)
		}
		if d.Kind != "Dashboard" || d.Metadata.Project != "lab" || names[d.Metadata.Name] {
			t.Errorf("%s: kind %q project %q name %q", a.ID, d.Kind, d.Metadata.Project, d.Metadata.Name)
		}
		names[d.Metadata.Name] = true
		used := map[string]int{}
		for _, g := range d.Spec.Layouts {
			for _, it := range g.Spec.Items {
				key := strings.TrimPrefix(it.Content["$ref"], "#/spec/panels/")
				if _, ok := d.Spec.Panels[key]; !ok {
					t.Errorf("%s: layout refers to missing panel %q", a.ID, key)
				}
				used[key]++
				if it.X < 0 || it.X+it.Width > 24 {
					t.Errorf("%s: item %s outside the grid", a.ID, key)
				}
			}
		}
		for key, p := range d.Spec.Panels {
			if used[key] != 1 {
				t.Errorf("%s: panel %s laid out %d times", a.ID, key, used[key])
			}
			if !known[p.Spec.Plugin.Kind] {
				t.Errorf("%s: unknown plugin %s", a.ID, p.Spec.Plugin.Kind)
			}
			for _, q := range p.Spec.Queries {
				spec := q.Spec.Plugin.Spec.(map[string]any)
				if _, err := prometheus.ParsePromQL(strings.ReplaceAll(spec["query"].(string), "$env", "prod")); err != nil {
					t.Errorf("%s: %v", a.ID, err)
				}
			}
		}
	}
}

func TestName(t *testing.T) {
	a := ir.Asset{Origin: ir.Origin{Vendor: "datadog", ID: "abc/def ghi"}}
	if got := Name(a); got != "opsmk-datadog-abc-def-ghi" {
		t.Errorf("Name = %q", got)
	}
}
