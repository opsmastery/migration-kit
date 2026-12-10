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

// sloCorpusSize is the number of generated SLOs added to the three
// hand-built estate SLOs.
const sloCorpusSize = 20

var sloSnapshotPath = filepath.Join("..", "..", "..", "testdata", "datadog", "slos-snapshot.json")

// The SLO corpus (estate plus generated SLOs) reads through the paged list
// endpoint into a valid, graded snapshot, pinned as a golden file for the
// OpenSLO writer and the CLI tests.
func TestSLOCorpus(t *testing.T) {
	var slos []json.RawMessage
	slos = append(slos, readEstate(t, "slos")...)
	for i, s := range synth.SLOs(sloCorpusSize) {
		b, _ := json.Marshal(s)
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		m["id"] = fmt.Sprintf("5105%028x", i+1)
		b, _ = json.Marshal(m)
		slos = append(slos, b)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get
		switch r.URL.Path {
		case "/api/v1/monitor":
			_, _ = w.Write([]byte(`[]`))
		case "/api/v1/dashboard":
			_, _ = w.Write([]byte(`{"dashboards": []}`))
		case "/api/v1/slo":
			offset, _ := strconv.Atoi(q("offset"))
			limit, _ := strconv.Atoi(q("limit"))
			lo, hi := min(offset, len(slos)), min(offset+limit, len(slos))
			_ = json.NewEncoder(w).Encode(map[string]any{"data": slos[lo:hi]})
		default:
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
	if len(snap.Assets) != 3+sloCorpusSize {
		t.Fatalf("%d assets, want %d", len(snap.Assets), 3+sloCorpusSize)
	}
	grades := map[ir.Grade]int{}
	for _, a := range snap.Assets {
		if err := a.ValidateGraded(); err != nil {
			t.Errorf("%s: %v", a.ID, err)
		}
		grades[a.Grade]++
	}
	if grades[ir.GradeApproximate] != 2+sloCorpusSize || grades[ir.GradeManual] != 1 {
		t.Errorf("grades = %v, want %d approximate (metric SLOs) and 1 manual (the monitor SLO)", grades, 2+sloCorpusSize)
	}

	snap.ExtractedAt = time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	data, err := encodeIndented(snap)
	if err != nil {
		t.Fatal(err)
	}
	writeOrCompare(t, sloSnapshotPath, data)
}
