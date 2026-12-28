package parity

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/parity/backend"
)

func dynatraceFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "dynatrace", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The recorded firing history is matched to the detector in the recorded
// snapshot by its settings object id, and gives the source side of alert
// parity: one firing, for us-east, 21:20 to 21:36 UTC on 2026-12-24. The
// pair is unproven, never pass: no rule is translated yet.
func TestDynatraceDetectorFirings(t *testing.T) {
	var snap ir.Snapshot
	if err := json.Unmarshal(dynatraceFixture(t, "snapshot.json"), &snap); err != nil {
		t.Fatal(err)
	}
	var detector ir.Asset
	for _, a := range snap.Assets {
		if a.Kind == ir.KindMonitor {
			detector = a
		}
	}
	if detector.ID == "" || len(detector.Queries) != 1 || detector.Queries[0].Reads == nil {
		t.Fatalf("no detector with a read query in the snapshot: %+v", detector)
	}
	dims := detector.Queries[0].Reads.Metrics[0].By
	evs, err := backend.DecodeDavisEvents(dynatraceFixture(t, filepath.Join("platform", "query_davis_events_detector.json")))
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 24, 21, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	old := FiringsFromDavisEvents(evs, detector.Origin.ID, dims, start, end)
	ivs := old[`{region="us-east"}`]
	if len(old) != 1 || len(ivs) != 1 || !ivs[0].Start.Equal(start.Add(20*time.Minute)) || !ivs[0].End.Equal(start.Add(36*time.Minute)) {
		t.Fatalf("firings = %+v", old)
	}
	res := SourceOnly(old)
	if res.Status != StatusUnproven || res.Old != 1 || res.New != 0 || res.Matched != 0 {
		t.Errorf("result = %+v", res)
	}
	// Another detector's id matches nothing.
	if got := FiringsFromDavisEvents(evs, "another-object", dims, start, end); len(got) != 0 {
		t.Errorf("firings for another detector: %+v", got)
	}
	// With no old firing the pair is still unproven, not a pass.
	if res := SourceOnly(nil); res.Status != StatusUnproven || res.Old != 0 {
		t.Errorf("empty = %+v", res)
	}
}

func TestFiringsFromDavisEvents(t *testing.T) {
	at := func(m int) time.Time { return time.Date(2026, 12, 24, 21, m, 0, 0, time.UTC) }
	ev := func(id, status string, ts, s, e int, region, object, schema string) backend.DavisEvent {
		d := backend.DavisEvent{ID: id, Status: status, Timestamp: at(ts), Start: at(s), SettingsObjectID: object,
			SettingsSchemaID: schema, Fields: map[string]string{"region": region, "event.name": "x"}}
		if e >= 0 {
			d.End = at(e)
		}
		return d
	}
	const obj, schema = "obj", AnomalyDetectorSchema
	evs := []backend.DavisEvent{
		ev("1", "ACTIVE", 6, 5, 8, "eu", obj, schema),            // an older state of event 1
		ev("1", "CLOSED", 12, 5, 10, "eu", obj, schema),          // its latest state: 5 to 10
		ev("2", "ACTIVE", 31, 30, 33, "eu", obj, schema),         // still open: fires to the window end
		ev("3", "CLOSED", 25, 20, 24, "us", obj, schema),         // another group
		ev("4", "CLOSED", 25, 20, 24, "us", "other", schema),     // another detector
		ev("5", "CLOSED", 25, 20, 24, "us", obj, "builtin:else"), // another schema
		ev("6", "CLOSED", 0, -30, -10, "us", obj, schema),        // before the window
		ev("7", "CLOSED", 50, -5, 3, "ap", obj, schema),          // starts before the window: clipped
	}
	evs[6].Start, evs[6].End = at(0).Add(-30*time.Minute), at(0).Add(-10*time.Minute)
	evs[7].Start = at(0).Add(-5 * time.Minute)
	got := FiringsFromDavisEvents(evs, obj, []string{"region"}, at(0), at(45))
	want := map[string][]Interval{
		`{region="eu"}`: {{Start: at(5), End: at(10)}, {Start: at(30), End: at(45)}},
		`{region="us"}`: {{Start: at(20), End: at(24)}},
		`{region="ap"}`: {{Start: at(0), End: at(3)}},
	}
	if len(got) != len(want) {
		t.Fatalf("firings = %+v", got)
	}
	for k, w := range want {
		g := got[k]
		if len(g) != len(w) {
			t.Fatalf("%s = %+v, want %+v", k, g, w)
		}
		for i := range w {
			if !g[i].Start.Equal(w[i].Start) || !g[i].End.Equal(w[i].End) {
				t.Errorf("%s[%d] = %+v, want %+v", k, i, g[i], w[i])
			}
		}
	}
	// No dimension: one group for the whole detector.
	if all := FiringsFromDavisEvents(evs, obj, nil, at(0), at(45)); len(all) != 1 || len(all["{}"]) != 4 {
		t.Errorf("ungrouped = %+v", all)
	}
	if res := SourceOnly(got); res.Status != StatusUnproven || res.Old != 4 {
		t.Errorf("source only = %+v", res)
	}
}
