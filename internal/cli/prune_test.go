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
