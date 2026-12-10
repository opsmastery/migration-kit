package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func runCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := NewRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

func TestAssess(t *testing.T) {
	snap := filepath.Join("..", "..", "testdata", "datadog", "dashboards-snapshot.json")
	usage := filepath.Join("..", "..", "testdata", "datadog", "estate", "usage.csv")
	out, err := runCLI(t, "assess", "-i", snap, "--usage", usage, "--now", "2026-12-09", "--effort-rebuild-panel", "2")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"Estate: 45 datadog assets", "Retire: 1 asset(s)", "OTel Demo: Infrastructure", "x 2.00 h"} {
		if !strings.Contains(out, s) {
			t.Errorf("output lacks %q:\n%s", s, out)
		}
	}
	out, err = runCLI(t, "assess", "-i", snap, "--format", "json")
	if err != nil {
		t.Fatal(err)
	}
	var a struct {
		SchemaVersion string `json:"schemaVersion"`
		Assets        int    `json:"assets"`
	}
	if err := json.Unmarshal([]byte(out), &a); err != nil || a.Assets != 45 {
		t.Errorf("json: %v %+v", err, a)
	}
	for _, bad := range [][]string{
		{"assess", "-i", snap, "--format", "xml"},
		{"assess", "-i", snap, "--idle-days", "0"},
		{"assess", "-i", snap, "--usage", usage, "--now", "yesterday"},
		{"assess", "-i", "missing.json"},
	} {
		if _, err := runCLI(t, bad...); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
