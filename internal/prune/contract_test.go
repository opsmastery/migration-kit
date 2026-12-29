package prune

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The usage CSV is a contract with Telemetry Value Tracker: "tvt usage"
// writes it and ReadUsage reads it. testdata/contract/tvt-usage holds a
// copy of the golden files tvt writes with its real command and tests
// byte for byte (tvt: testdata/contract/usage). scripts/sync-tvt-contract.sh
// makes the copies and records the tvt commit and the SHA-256 of each in
// source.json. These tests run the real reader on the copies.

const contractDir = "../../testdata/contract/tvt-usage"

type contractSource struct {
	Module  string            `json:"module"`
	Path    string            `json:"path"`
	Commit  string            `json:"commit"`
	Version string            `json:"version"`
	Files   map[string]string `json:"files"`
}

func readContractSource(t *testing.T) contractSource {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(contractDir, "source.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s contractSource
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		t.Fatalf("source.json: %v", err)
	}
	return s
}

// A copy that was edited by hand no longer matches the record the copy
// script wrote, and neither does a file the script did not copy.
func TestTVTUsageContractCopiesAreUnedited(t *testing.T) {
	s := readContractSource(t)
	if s.Module != "github.com/opsmastery/tvt" || s.Path != "testdata/contract/usage" {
		t.Errorf("source.json names %q %q", s.Module, s.Path)
	}
	if s.Commit == "" && s.Version == "" {
		t.Error("source.json names neither a tvt commit nor a tvt version")
	}
	if s.Commit != "" && (len(s.Commit) != 40 || strings.Trim(s.Commit, "0123456789abcdef") != "") {
		t.Errorf("source.json commit %q is not a full commit id", s.Commit)
	}
	for _, name := range []string{"datadog.csv", "dynatrace.csv"} {
		if _, ok := s.Files[name]; !ok {
			t.Errorf("source.json does not record %s", name)
		}
	}
	entries, err := os.ReadDir(contractDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if name == "source.json" || name == "README.md" {
			continue
		}
		want, ok := s.Files[name]
		if !ok {
			t.Errorf("%s is not in source.json: copies come from scripts/sync-tvt-contract.sh only", name)
			continue
		}
		b, err := os.ReadFile(filepath.Join(contractDir, name))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s was changed after it was copied from tvt: SHA-256 %s, source.json records %s. "+
				"Do not edit a copy. Change the file in tvt and run scripts/sync-tvt-contract.sh", name, got, want)
		}
	}
}

func contractFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(contractDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func day(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

// The reader gives exactly these rows for tvt's files: every asset id as
// opsmk extract writes it, with the time tvt wrote. A row tvt adds,
// drops or changes shows here when the copy is refreshed.
func TestTVTUsageContractRows(t *testing.T) {
	cases := []struct {
		file, vendor string
		want         Usage
	}{
		{"datadog.csv", "datadog", Usage{
			"datadog-dashboard-abc-def":     day("2026-12-19T10:00:00Z"),
			"datadog-dashboard-zzz-yyy-xxx": day("2026-12-01T00:00:00Z"),
			"datadog-monitor-1":             day("2026-12-20T04:00:00Z"),
			"datadog-monitor-2":             day("2026-12-14T01:00:00Z"),
			"datadog-monitor-3":             day("2026-08-01T00:00:00Z"),
			"datadog-monitor-9":             day("2026-12-20T04:00:00Z"),
			"datadog-slo-slo-a":             day("2026-12-19T10:00:00Z"),
			"datadog-slo-slo-b":             day("2026-12-17T00:00:00Z"),
			"datadog-slo-slo-c":             day("2026-12-20T04:00:00Z"),
			"datadog-slo-slo-d":             day("2026-11-20T00:00:00Z"),
		}},
		{"dynatrace.csv", "dynatrace", Usage{
			"dynatrace-dashboard-00000000-0000-4000-8000-000000000002": day("2026-12-20T03:46:09Z"),
		}},
	}
	for _, c := range cases {
		raw := contractFile(t, c.file)
		got, err := ReadUsage(bytes.NewReader(raw), c.vendor)
		if err != nil {
			t.Errorf("%s: the reader refuses the file tvt usage writes: %v", c.file, err)
			continue
		}
		for id, at := range c.want {
			g, ok := got[id]
			switch {
			case !ok:
				t.Errorf("%s: no row for %s", c.file, id)
			case !g.Equal(at):
				t.Errorf("%s: %s last used %s, want %s", c.file, id, g.Format(time.RFC3339), at.Format(time.RFC3339))
			case g.IsZero():
				t.Errorf("%s: %s read as no use seen", c.file, id)
			}
		}
		for id := range got {
			if _, ok := c.want[id]; !ok {
				t.Errorf("%s: unexpected row %s", c.file, id)
			}
		}
		// Every data line became its own asset: none merged, none dropped.
		recs, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		if len(recs)-1 != len(got) {
			t.Errorf("%s: %d data lines, %d assets read", c.file, len(recs)-1, len(got))
		}
	}
}

// A usage file from another vendor than the snapshot's is refused, with
// both vendors named. Reading it would retire nothing and say nothing.
func TestTVTUsageContractRefusesOtherVendor(t *testing.T) {
	for _, c := range []struct{ file, fileVendor, snapshotVendor string }{
		{"datadog.csv", "datadog", "dynatrace"},
		{"dynatrace.csv", "dynatrace", "datadog"},
	} {
		u, err := ReadUsage(bytes.NewReader(contractFile(t, c.file)), c.snapshotVendor)
		if err == nil {
			t.Errorf("%s read for a %s snapshot: %d rows, want a refusal", c.file, c.snapshotVendor, len(u))
			continue
		}
		if !strings.Contains(err.Error(), "a "+c.fileVendor+" usage row") || !strings.Contains(err.Error(), "the snapshot is from "+c.snapshotVendor) {
			t.Errorf("%s for a %s snapshot: %v", c.file, c.snapshotVendor, err)
		}
	}
}
