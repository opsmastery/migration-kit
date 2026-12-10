package datadog

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/synth"
)

var update = flag.Bool("update", false, "regenerate the synthetic corpus and its snapshot")

// The synthetic monitor corpus lives in the repo-level testdata folder so the
// conformance suite and CLI tests can read the same files.
var (
	corpusPath   = filepath.Join("..", "..", "..", "testdata", "datadog", "monitors.json")
	snapshotPath = filepath.Join("..", "..", "..", "testdata", "datadog", "snapshot.json")
)

// corpusSize is the number of generated monitors (plan M1: 200 or more).
const corpusSize = 240

func encodeIndented(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	err := enc.Encode(v)
	return b.Bytes(), err
}

func writeOrCompare(t *testing.T, path string, got []byte) {
	t.Helper()
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test -update to create it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s is out of date (run go test ./internal/source/datadog -update and review the diff)", path)
	}
}

// The committed corpus is exactly what the generator produces.
func TestSyntheticCorpusIsGenerated(t *testing.T) {
	data, err := encodeIndented(synth.Monitors(corpusSize))
	if err != nil {
		t.Fatal(err)
	}
	writeOrCompare(t, corpusPath, data)
}

// The corpus, served page by page like the real API, reads into a snapshot
// that validates against the IR, with every asset graded and explained.
func TestSyntheticCorpusReadsIntoValidIR(t *testing.T) {
	raw, err := os.ReadFile(corpusPath)
	if err != nil {
		t.Fatal(err)
	}
	var all []json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		t.Fatal(err)
	}
	if len(all) < 200 {
		t.Fatalf("corpus has %d monitors, want at least 200", len(all))
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/api/v1/monitor":
			page, _ := strconv.Atoi(q.Get("page"))
			size, _ := strconv.Atoi(q.Get("page_size"))
			lo, hi := min(page*size, len(all)), min((page+1)*size, len(all))
			_ = json.NewEncoder(w).Encode(all[lo:hi])
		case "/api/v1/dashboard":
			_, _ = w.Write([]byte(`{"dashboards": []}`))
		case "/api/v1/slo":
			_, _ = w.Write([]byte(`{"data": []}`))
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
		t.Fatalf("snapshot does not validate: %v", err)
	}
	if len(snap.Assets) != len(all) {
		t.Fatalf("read %d assets, corpus has %d", len(snap.Assets), len(all))
	}
	grades := map[ir.Grade]int{}
	for _, a := range snap.Assets {
		if err := a.ValidateGraded(); err != nil {
			t.Errorf("asset %s: %v", a.ID, err)
		}
		grades[a.Grade]++
	}
	// The corpus must exercise both outcomes of the reader.
	if grades[ir.GradeApproximate] == 0 || grades[ir.GradeManual] == 0 {
		t.Errorf("grades = %v, want both approximate and manual", grades)
	}

	snap.ExtractedAt = time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	data, err := encodeIndented(snap)
	if err != nil {
		t.Fatal(err)
	}
	writeOrCompare(t, snapshotPath, data)
}
