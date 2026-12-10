package datadog

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/translate"
)

var estateDir = filepath.Join("..", "..", "..", "testdata", "datadog", "estate")

// readEstate loads every JSON object in one estate folder, sorted by file name.
func readEstate(t *testing.T, kind string) []json.RawMessage {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(estateDir, kind, "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no %s in %s: %v", kind, estateDir, err)
	}
	sort.Strings(files)
	var out []json.RawMessage
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, data)
	}
	return out
}

// estateServer serves the prototype estate the way the list endpoints do:
// monitors as a bare array, dashboards as summaries, SLOs under "data".
func estateServer(t *testing.T) *httptest.Server {
	monitors := readEstate(t, "monitors")
	slos := readEstate(t, "slos")
	var summaries []map[string]any
	details := map[string]json.RawMessage{}
	for _, d := range readEstate(t, "dashboards") {
		var full struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		}
		if err := json.Unmarshal(d, &full); err != nil {
			t.Fatal(err)
		}
		summaries = append(summaries, map[string]any{"id": full.ID, "title": full.Title, "layout_type": "ordered"})
		details["/api/v1/dashboard/"+full.ID] = d
	}
	page := func(items int, q func(string) string, pageKey, sizeKey string, offset bool) (int, int) {
		p, _ := strconv.Atoi(q(pageKey))
		n, _ := strconv.Atoi(q(sizeKey))
		lo := p * n
		if offset {
			lo = p
		}
		return min(lo, items), min(lo+n, items)
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get
		switch r.URL.Path {
		case "/api/v1/monitor":
			lo, hi := page(len(monitors), q, "page", "page_size", false)
			_ = json.NewEncoder(w).Encode(monitors[lo:hi])
		case "/api/v1/dashboard":
			lo, hi := page(len(summaries), q, "start", "count", true)
			_ = json.NewEncoder(w).Encode(map[string]any{"dashboards": summaries[lo:hi]})
		case "/api/v1/slo":
			lo, hi := page(len(slos), q, "offset", "limit", true)
			_ = json.NewEncoder(w).Encode(map[string]any{"data": slos[lo:hi]})
		default:
			if d, ok := details[r.URL.Path]; ok {
				_, _ = w.Write(d)
				return
			}
			http.NotFound(w, r)
		}
	}))
}

// The prototype estate reads into a valid, fully graded snapshot, and the
// monitors translate. Dashboards are read with their widgets.
func TestPrototypeEstate(t *testing.T) {
	srv := estateServer(t)
	defer srv.Close()
	var waits []time.Duration
	snap, err := testClient(srv, &waits).Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := snap.Validate(); err != nil {
		t.Fatal(err)
	}
	kinds := map[ir.AssetKind]int{}
	for _, a := range snap.Assets {
		if err := a.ValidateGraded(); err != nil {
			t.Errorf("%s: %v", a.ID, err)
		}
		kinds[a.Kind]++
	}
	if kinds[ir.KindMonitor] != 22 || kinds[ir.KindDashboard] != 5 || kinds[ir.KindSLO] != 3 {
		t.Errorf("asset kinds = %v, want 22 monitors, 5 dashboards, 3 SLOs", kinds)
	}

	panels := 0
	for _, a := range snap.Assets {
		if a.Kind == ir.KindDashboard {
			if len(a.Panels) == 0 {
				t.Errorf("%s: no panels", a.ID)
			}
			panels += countPanels(a.Panels)
		}
	}
	t.Logf("prototype estate dashboards: %d panels", panels)

	out, err := translate.Run(*snap, translate.Options{GeneratedAt: time.Unix(0, 0)})
	if err != nil {
		t.Fatal(err)
	}
	c := out.Report.Coverage
	// 22 monitors, 5 dashboards and 3 SLOs: two metric SLOs give three
	// OpenSLO files (one has two windows); the monitor SLO is manual.
	if c.Total != 30 || c.Approximate+c.Manual != 30 || len(out.Dashboards) != 5 || len(out.SLOs) != 3 {
		t.Errorf("coverage = %+v, %d dashboards, %d SLO files", c, len(out.Dashboards), len(out.SLOs))
	}
	t.Logf("prototype estate: %d approximate, %d manual", c.Approximate, c.Manual)
}

func countPanels(ps []ir.Panel) int {
	n := 0
	for _, p := range ps {
		if p.Type == ir.PanelGroup {
			n += countPanels(p.Panels)
			continue
		}
		n++
	}
	return n
}
