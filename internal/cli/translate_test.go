package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opsmastery/migration-kit/internal/ir"
)

var corpusSnapshot = filepath.Join("..", "..", "testdata", "datadog", "snapshot.json")

func runTranslate(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	out := t.TempDir()
	root := NewRoot()
	var stdout bytes.Buffer
	root.SetOut(&stdout)
	root.SetArgs(append([]string{"translate", "-i", corpusSnapshot, "-o", out}, args...))
	err := root.Execute()
	return out, stdout.String(), err
}

func TestTranslateWritesEveryOutput(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "1765281600")
	out, stdout, err := runTranslate(t)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{rulesFile, reportJSON, reportHTML, reportMD, unmappedJSON} {
		info, err := os.Stat(filepath.Join(out, filepath.FromSlash(f)))
		if err != nil || info.Size() == 0 {
			t.Errorf("%s: %v", f, err)
		}
	}
	for _, want := range []string{"Translated 240 assets", "mappings: built-in"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("summary lacks %q:\n%s", want, stdout)
		}
	}
	report, _ := os.ReadFile(filepath.Join(out, filepath.FromSlash(reportJSON)))
	if !strings.Contains(string(report), `"generatedAt": "2025-12-09T12:00:00Z"`) {
		t.Error("SOURCE_DATE_EPOCH was not used for the generation time")
	}
}

// Two runs with SOURCE_DATE_EPOCH set give identical files.
func TestTranslateIsReproducible(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "1765281600")
	a, _, err := runTranslate(t)
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := runTranslate(t)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{rulesFile, reportJSON, reportHTML, reportMD, unmappedJSON} {
		x, _ := os.ReadFile(filepath.Join(a, filepath.FromSlash(f)))
		y, _ := os.ReadFile(filepath.Join(b, filepath.FromSlash(f)))
		if !bytes.Equal(x, y) {
			t.Errorf("%s differs between runs", f)
		}
	}
}

func TestTranslateMappingFlags(t *testing.T) {
	_, stdout, err := runTranslate(t, "--no-mappings")
	if err != nil || !strings.Contains(stdout, "mappings: none") {
		t.Errorf("--no-mappings: err %v, summary %s", err, stdout)
	}
	_, stdout, err = runTranslate(t, "--mappings", filepath.Join("..", "..", "mappings"))
	if err != nil || !strings.Contains(stdout, "entries") {
		t.Errorf("--mappings: err %v, summary %s", err, stdout)
	}
	if _, _, err := runTranslate(t, "--mappings", "x", "--no-mappings"); err == nil {
		t.Error("--mappings with --no-mappings must fail")
	}
	if _, _, err := runTranslate(t, "--strategy", "Nope"); err == nil {
		t.Error("an unknown strategy must fail")
	}
}

func TestTranslateBadInput(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(bad, []byte(`{"schemaVersion": "opsmk.dev/ir/v1alpha1", "vendor": "datadog", "surprise": 1}`), 0o644)
	for name, args := range map[string][]string{
		"missing file":  {"translate", "-i", filepath.Join(dir, "nope.json"), "-o", dir},
		"unknown field": {"translate", "-i", bad, "-o", dir},
	} {
		t.Run(name, func(t *testing.T) {
			root := NewRoot()
			root.SetOut(&bytes.Buffer{})
			root.SetArgs(args)
			if err := root.Execute(); err == nil {
				t.Error("expected an error")
			}
		})
	}
	t.Setenv("SOURCE_DATE_EPOCH", "soon")
	if _, _, err := runTranslate(t); err == nil {
		t.Error("a bad SOURCE_DATE_EPOCH must fail")
	}
}

// Retranslating after prune removes the files of retired assets from the
// same output folder: the retired dashboard's JSON and, once no monitor is
// left, the rule file. Files translate did not write stay.
func TestTranslateRemovesRetiredOutputs(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "1765281600")
	mons, err := readSnapshot(corpusSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	dash, err := readSnapshot(filepath.Join("..", "..", "testdata", "datadog", "dashboards-snapshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	snap := mons
	snap.Assets = append(append([]ir.Asset(nil), mons.Assets...), dash.Assets...)
	dir := t.TempDir()
	in := filepath.Join(dir, "snap.json")
	out := filepath.Join(dir, "out")
	write := func(s ir.Snapshot) {
		data, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(in, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func() string {
		root := NewRoot()
		var stdout bytes.Buffer
		root.SetOut(&stdout)
		root.SetArgs([]string{"translate", "-i", in, "-o", out, "--dashboards", "both"})
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		return stdout.String()
	}
	write(snap)
	run()
	perses, _ := filepath.Glob(filepath.Join(out, "perses", "*.json"))
	grafana, _ := filepath.Glob(filepath.Join(out, "grafana", "*.json"))
	if len(perses) < 2 || len(perses) != len(grafana) {
		t.Fatalf("first run: %d perses, %d grafana files", len(perses), len(grafana))
	}
	keep := filepath.Join(out, "perses", "hand-made.json")
	if err := os.WriteFile(keep, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Retire every monitor and the first dashboard, as prune would.
	retiredDash := ""
	for i := range snap.Assets {
		a := &snap.Assets[i]
		if a.Kind == ir.KindMonitor || (a.Kind == ir.KindDashboard && retiredDash == "") {
			if a.Kind == ir.KindDashboard {
				retiredDash = a.ID
			}
			a.Grade = ir.GradeRetire
		}
	}
	write(snap)
	stdout := run()
	if _, err := os.Stat(filepath.Join(out, filepath.FromSlash(rulesFile))); !os.IsNotExist(err) {
		t.Errorf("rule file still there after every monitor was retired: %v", err)
	}
	after, _ := filepath.Glob(filepath.Join(out, "perses", "*.json"))
	if len(after) != len(perses) { // one fewer generated, plus hand-made.json
		t.Errorf("perses files: %d before, %d after (want one removed, hand-made kept)", len(perses), len(after))
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("a file translate did not write was removed: %v", err)
	}
	if g, _ := filepath.Glob(filepath.Join(out, "grafana", "*.json")); len(g) != len(grafana)-1 {
		t.Errorf("grafana files: %d before, %d after", len(grafana), len(g))
	}
	if !strings.Contains(stdout, "Removed 3 file(s)") {
		t.Errorf("summary does not report the removals (retired %s):\n%s", retiredDash, stdout)
	}
}

// The default writes Perses only; going back from "both" removes the
// Grafana files the earlier run wrote.
func TestTranslateDashboardsFlag(t *testing.T) {
	out := t.TempDir()
	in := filepath.Join("..", "..", "testdata", "datadog", "dashboards-snapshot.json")
	run := func(args ...string) {
		root := NewRoot()
		root.SetOut(&bytes.Buffer{})
		root.SetArgs(append([]string{"translate", "-i", in, "-o", out}, args...))
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
	}
	count := func(dir string) int {
		files, _ := filepath.Glob(filepath.Join(out, dir, "*.json"))
		return len(files)
	}
	run("--dashboards", "both")
	if count("perses") == 0 || count("grafana") != count("perses") {
		t.Fatalf("both: %d perses, %d grafana", count("perses"), count("grafana"))
	}
	run()
	if count("perses") == 0 || count("grafana") != 0 {
		t.Errorf("default after both: %d perses, %d grafana", count("perses"), count("grafana"))
	}
	root := NewRoot()
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"translate", "-i", in, "-o", out, "--dashboards", "pdf"})
	if err := root.Execute(); err == nil {
		t.Error("--dashboards pdf was accepted")
	}
}
