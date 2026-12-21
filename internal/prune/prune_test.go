package prune

import (
	"os"
	"path/filepath"
	"slices"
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

func TestKeepDependencies(t *testing.T) {
	assets := []ir.Asset{
		{ID: "dash-used", DependsOn: []string{"slo-a"}},
		{ID: "slo-a", DependsOn: []string{"mon-1", "mon-missing"}},
		{ID: "mon-1"},
		{ID: "comp", DependsOn: []string{"mon-2"}},
		{ID: "mon-2"},
		{ID: "dash-stale", DependsOn: []string{"mon-3"}},
		{ID: "mon-3"},
		{ID: "loop-a", DependsOn: []string{"loop-b"}},
		{ID: "loop-b", DependsOn: []string{"loop-a"}},
	}
	cands := []Candidate{
		{AssetID: "slo-a", Reason: "r-slo"},
		{AssetID: "mon-1", Reason: "r1"},
		{AssetID: "mon-2", Reason: "r2"},
		{AssetID: "dash-stale", Reason: "r-dash"},
		{AssetID: "mon-3", Reason: "r3"},
		{AssetID: "loop-a", Reason: "ra"},
		{AssetID: "loop-b", Reason: "rb"},
	}
	left, kept := KeepDependencies(assets, cands)
	var gotLeft []string
	for _, c := range left {
		gotLeft = append(gotLeft, c.AssetID)
	}
	// A stale dashboard retires with the monitor it alone uses; a cycle
	// of candidates retires together.
	if want := []string{"dash-stale", "mon-3", "loop-a", "loop-b"}; !slices.Equal(gotLeft, want) {
		t.Errorf("left = %v, want %v", gotLeft, want)
	}
	// The used dashboard keeps its SLO, the SLO its monitor (a chain), and
	// the composite (no evidence, so kept) its member.
	want := []Kept{
		{AssetID: "slo-a", By: "dash-used", Reason: "r-slo"},
		{AssetID: "mon-2", By: "comp", Reason: "r2"},
		{AssetID: "mon-1", By: "slo-a", Reason: "r1"},
	}
	if !slices.Equal(kept, want) {
		t.Errorf("kept = %+v, want %+v", kept, want)
	}

	marked := Mark(assets, left, kept)
	for _, a := range marked {
		switch a.ID {
		case "mon-1":
			if a.Grade == ir.GradeRetire || len(a.Notes) != 1 || a.Notes[0].Code != NoteKeptDependent || !strings.Contains(a.Notes[0].Message, "slo-a uses it") {
				t.Errorf("mon-1 = %+v", a)
			}
		case "mon-3":
			if a.Grade != ir.GradeRetire {
				t.Errorf("mon-3 grade %q, want retire", a.Grade)
			}
		}
	}
}

// tvt usage names the vendor in the source column. A Dynatrace row builds
// a Dynatrace asset id, and a row from another vendor than the snapshot's
// is refused rather than read as the snapshot's.
func TestReadUsageVendorOfTheRow(t *testing.T) {
	dt := "kind,id,last_used,source\ndashboard,11111111-2222-4333-8444-555555555555,2026-12-20T03:46:09Z,dynatrace:query-log-view\n"
	u, err := ReadUsage(strings.NewReader(dt), "dynatrace")
	if err != nil {
		t.Fatal(err)
	}
	if got := u["dynatrace-dashboard-11111111-2222-4333-8444-555555555555"]; got.Format("2006-01-02") != "2026-12-20" {
		t.Errorf("usage = %v", u)
	}
	if _, err := ReadUsage(strings.NewReader(dt), "datadog"); err == nil || !strings.Contains(err.Error(), "dynatrace usage row") {
		t.Errorf("a Dynatrace row with a Datadog snapshot: err = %v", err)
	}
	dd := "kind,id,last_used,source\nmonitor,42,2026-12-01,datadog:last-state-change\n"
	if _, err := ReadUsage(strings.NewReader(dd), "dynatrace"); err == nil {
		t.Error("a Datadog row with a Dynatrace snapshot was accepted")
	}
	if _, err := ReadUsage(strings.NewReader(dd), "datadog"); err != nil {
		t.Errorf("a Datadog row with a Datadog snapshot: %v", err)
	}
	// A source that names no known vendor is still just a note.
	if _, err := ReadUsage(strings.NewReader("kind,id,last_used,source\nmonitor,42,2026-12-01,audit trail: export\n"), "datadog"); err != nil {
		t.Errorf("a free-text source: %v", err)
	}
}
