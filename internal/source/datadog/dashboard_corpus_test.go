package datadog

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/synth"
)

// dashboardCorpusSize is the number of generated dashboards added to the
// five hand-built estate dashboards.
const dashboardCorpusSize = 40

var dashboardSnapshotPath = filepath.Join("..", "..", "..", "testdata", "datadog", "dashboards-snapshot.json")

// The dashboard corpus (estate plus generated dashboards) reads through the
// list and detail endpoints into a valid, fully graded snapshot, pinned as a
// golden file for the writer tests and the conformance suite.
func TestDashboardCorpus(t *testing.T) {
	details := map[string]json.RawMessage{}
	var summaries []map[string]any
	add := func(id string, body []byte) {
		var m map[string]any
		if err := json.Unmarshal(body, &m); err != nil {
			t.Fatal(err)
		}
		m["id"] = id
		b, _ := json.Marshal(m)
		details["/api/v1/dashboard/"+id] = b
		summaries = append(summaries, map[string]any{"id": id, "title": m["title"]})
	}
	for _, d := range readEstate(t, "dashboards") {
		var head struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(d, &head)
		add(head.ID, d)
	}
	for i, d := range synth.Dashboards(dashboardCorpusSize) {
		b, _ := json.Marshal(d)
		add(fmt.Sprintf("syn-%03d", i), b)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get
		switch r.URL.Path {
		case "/api/v1/monitor":
			_, _ = w.Write([]byte(`[]`))
		case "/api/v1/slo":
			_, _ = w.Write([]byte(`{"data": []}`))
		case "/api/v1/dashboard":
			start, _ := strconv.Atoi(q("start"))
			count, _ := strconv.Atoi(q("count"))
			lo, hi := min(start, len(summaries)), min(start+count, len(summaries))
			_ = json.NewEncoder(w).Encode(map[string]any{"dashboards": summaries[lo:hi]})
		default:
			if d, ok := details[r.URL.Path]; ok {
				_, _ = w.Write(d)
				return
			}
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var waits []time.Duration
	snap, err := testClient(srv, &waits).Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := snap.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(snap.Assets) != 5+dashboardCorpusSize {
		t.Fatalf("%d assets, want %d", len(snap.Assets), 5+dashboardCorpusSize)
	}
	panels := map[ir.Grade]int{}
	for _, a := range snap.Assets {
		if err := a.ValidateGraded(); err != nil {
			t.Errorf("%s: %v", a.ID, err)
		}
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
		walk(a.Panels)
	}
	if panels[ir.GradeApproximate] == 0 || panels[ir.GradeManual] == 0 || panels[ir.GradeExact] == 0 {
		t.Errorf("panel grades = %v, want all three", panels)
	}
	t.Logf("panel grades: %v", panels)

	snap.ExtractedAt = time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	data, err := encodeIndented(snap)
	if err != nil {
		t.Fatal(err)
	}
	writeOrCompare(t, dashboardSnapshotPath, data)
}
