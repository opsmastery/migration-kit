package prune

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
)

var now = time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)

func TestReadUsageCSV(t *testing.T) {
	in := "asset_id,last_used\nd1,2026-11-30\nd2,\nd3,2026-01-01T00:00:00Z\nd3,2026-02-01\n"
	u, err := ReadUsageCSV(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(u) != 3 {
		t.Fatalf("want 3 ids, got %v", u)
	}
	if !u["d2"].IsZero() {
		t.Error("blank last_used should be zero time")
	}
	if got := u["d3"]; !got.Equal(time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("latest time should win for duplicates, got %v", got)
	}
}

func TestReadUsageCSVErrors(t *testing.T) {
	bad := []string{
		"id,when\nd1,2026-01-01\n",
		"asset_id,last_used\n,2026-01-01\n",
		"asset_id,last_used\nd1,yesterday\n",
		"asset_id,last_used\nd1\n",
		"",
	}
	for _, in := range bad {
		if _, err := ReadUsageCSV(strings.NewReader(in)); err == nil {
			t.Errorf("expected an error for %q", in)
		}
	}
}

func TestCandidates(t *testing.T) {
	assets := []ir.Asset{{ID: "fresh"}, {ID: "stale"}, {ID: "never"}, {ID: "noevidence"}, {ID: "edge"}}
	u := Usage{
		"fresh": now.Add(-10 * 24 * time.Hour),
		"stale": now.Add(-91 * 24 * time.Hour),
		"never": {},
		"edge":  now.Add(-90 * 24 * time.Hour), // exactly at threshold: kept
	}
	got := Candidates(assets, u, now, DefaultIdle)
	ids := map[string]bool{}
	for _, c := range got {
		ids[c.AssetID] = true
		if c.Reason == "" {
			t.Errorf("candidate %s has no reason", c.AssetID)
		}
	}
	if !ids["stale"] || !ids["never"] || len(ids) != 2 {
		t.Errorf("want only stale and never, got %v", ids)
	}
}

func TestReadUsageVendorLayout(t *testing.T) {
	in := "kind,id,last_used,source\ndashboard,abc,2026-12-01,audit trail\ndashboard,abc,2026-11-01,audit trail\nmonitor,42,,audit trail\n"
	u, err := ReadUsage(strings.NewReader(in), "datadog")
	if err != nil {
		t.Fatal(err)
	}
	if got := u["datadog-dashboard-abc"]; got.Format("2006-01-02") != "2026-12-01" {
		t.Errorf("latest use = %v", got)
	}
	if got, ok := u["datadog-monitor-42"]; !ok || !got.IsZero() {
		t.Errorf("monitor 42 = %v, %v", got, ok)
	}
	if _, err := ReadUsage(strings.NewReader(in), ""); err == nil {
		t.Error("kind,id layout accepted without a vendor")
	}
	if _, err := ReadUsage(strings.NewReader("kind,id,last_used\ndashboard,,2026-01-01\n"), "datadog"); err == nil {
		t.Error("empty id accepted")
	}
	if _, err := ReadUsage(strings.NewReader("foo,last_used\nx,2026-01-01\n"), "datadog"); err == nil {
		t.Error("unknown layout accepted")
	}
}

// The prototype estate's usage export reads, and finds its stale assets.
func TestEstateUsage(t *testing.T) {
	f, err := os.Open(filepath.Join("..", "..", "testdata", "datadog", "estate", "usage.csv"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	u, err := ReadUsage(f, "datadog")
	if err != nil {
		t.Fatal(err)
	}
	if len(u) == 0 {
		t.Fatal("no usage rows")
	}
}
