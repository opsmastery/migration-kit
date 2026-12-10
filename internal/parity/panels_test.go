package parity

import (
	"testing"
	"time"

	"github.com/opsmastery/migration-kit/internal/parity/backend"
)

var p0 = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

func series(labels map[string]string, n int, f func(i int) float64) backend.Series {
	s := backend.Series{Labels: labels}
	for i := range n {
		s.Points = append(s.Points, backend.Point{T: p0.Add(time.Duration(i) * time.Minute), V: f(i)})
	}
	return s
}

func TestComparePanel(t *testing.T) {
	h := func(v string) map[string]string { return map[string]string{"host": v} }
	ramp := func(i int) float64 { return float64(i + 1) }
	cases := []struct {
		name   string
		ref    []backend.Series
		other  []backend.Series
		want   Status
		median float64
	}{
		{"identical", []backend.Series{series(h("a"), 60, ramp)}, []backend.Series{series(h("a"), 60, ramp)}, StatusPass, 0},
		{"4% off passes", []backend.Series{series(h("a"), 60, ramp)}, []backend.Series{series(h("a"), 60, func(i int) float64 { return ramp(i) * 0.96 })}, StatusPass, 0.04},
		{"6% off fails", []backend.Series{series(h("a"), 60, ramp)}, []backend.Series{series(h("a"), 60, func(i int) float64 { return ramp(i) * 0.94 })}, StatusFail, 0.06},
		{"half the points: unproven", []backend.Series{series(h("a"), 60, ramp)}, []backend.Series{series(h("a"), 30, ramp)}, StatusUnproven, 0},
		{"missing series fails", []backend.Series{series(h("a"), 60, ramp), series(h("b"), 60, ramp)}, []backend.Series{series(h("a"), 60, ramp)}, StatusFail, 0},
		{"no reference data", nil, []backend.Series{series(h("a"), 60, ramp)}, StatusUnproven, 0},
		{"single series pair across labels", []backend.Series{series(nil, 60, ramp)}, []backend.Series{series(h("x"), 60, ramp)}, StatusPass, 0},
		{"zeros on both sides", []backend.Series{series(h("a"), 60, func(int) float64 { return 0 })}, []backend.Series{series(h("a"), 60, func(int) float64 { return 0 })}, StatusPass, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := ComparePanel(c.ref, c.other, DefaultPanelRule)
			if r.Status != c.want {
				t.Errorf("status %s, want %s (%+v)", r.Status, c.want, r)
			}
			if d := r.MedianRelDiff - c.median; d > 1e-9 || d < -1e-9 {
				t.Errorf("median %v, want %v", r.MedianRelDiff, c.median)
			}
		})
	}
	// Points 20 seconds off the grid still align.
	other := series(h("a"), 60, ramp)
	for i := range other.Points {
		other.Points[i].T = other.Points[i].T.Add(20 * time.Second)
	}
	if r := ComparePanel([]backend.Series{series(h("a"), 60, ramp)}, []backend.Series{other}, DefaultPanelRule); r.Status != StatusPass || r.Coverage != 1 {
		t.Errorf("off-grid: %+v", r)
	}
}

func TestRelDiff(t *testing.T) {
	for _, c := range []struct{ a, b, want float64 }{{0, 0, 0}, {1, 1, 0}, {100, 95, 0.05}, {-2, 2, 2}, {0, 5, 1}} {
		if got := RelDiff(c.a, c.b); got-c.want > 1e-12 || c.want-got > 1e-12 {
			t.Errorf("RelDiff(%v,%v) = %v", c.a, c.b, got)
		}
	}
}

// The one-series fallback pairs an unlabelled aggregate, never two
// different label sets.
func TestComparePanelFallbackOnlyUnlabelled(t *testing.T) {
	flat := func(i int) float64 { return 10 }
	r := ComparePanel([]backend.Series{series(map[string]string{"host": "a"}, 30, flat)},
		[]backend.Series{series(map[string]string{"host": "b"}, 30, flat)}, DefaultPanelRule)
	if r.Paired != 0 || r.Status == StatusPass {
		t.Errorf("host a vs host b: %+v", r)
	}
	r = ComparePanel([]backend.Series{series(map[string]string{"scope": "*"}, 30, flat)},
		[]backend.Series{series(nil, 30, flat)}, DefaultPanelRule)
	if r.Paired != 1 || r.Status != StatusPass {
		t.Errorf("unlabelled aggregate: %+v", r)
	}
}

// A one-minute burst: Datadog counts it in one step, the widened read
// (rate over 4m, times the step) spreads it over four. Compared raw, the
// panel fails; with the reference averaged over the same four steps, it
// passes.
func TestSmoothTrailingBurst(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	counts := map[int]float64{}
	for m := -3; m < 60; m++ {
		counts[m] = 10
	}
	counts[30] = 90
	var ref backend.Series
	for m := -3; m < 60; m++ {
		ref.Points = append(ref.Points, backend.Point{T: t0.Add(time.Duration(m) * time.Minute), V: counts[m]})
	}
	var other backend.Series
	for m := 0; m < 60; m++ {
		sum := 0.0
		for i := 0; i < 4; i++ {
			sum += counts[m-i]
		}
		other.Points = append(other.Points, backend.Point{T: t0.Add(time.Duration(m) * time.Minute), V: sum / 4})
	}
	rule := DefaultPanelRule
	rule.Step = time.Minute
	smoothed := SmoothTrailing([]backend.Series{ref}, time.Minute, 4, t0, t0.Add(59*time.Minute))
	if len(smoothed[0].Points) != 60 || !smoothed[0].Points[0].T.Equal(t0) {
		t.Fatalf("smoothed: %d points from %s", len(smoothed[0].Points), smoothed[0].Points[0].T)
	}
	res := ComparePanel(smoothed, []backend.Series{other}, rule)
	if res.Status != StatusPass || res.MedianRelDiff != 0 {
		t.Errorf("smoothed: %+v", res)
	}
	// Raw, the burst and the three steps after it differ. One burst in an
	// hour leaves the median alone; on a bursty series these points are the
	// majority and fail the panel.
	raw := ComparePanel([]backend.Series{ref}, []backend.Series{other}, rule)
	if raw.P95RelDiff == 0 {
		t.Errorf("raw comparison should differ around the burst: %+v", raw)
	}
}

// Datadog sends no point for an interval with no events; inside the
// window it counts as zero, as it does for rate() on the other side.
func TestSmoothTrailingGaps(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	ref := backend.Series{Points: []backend.Point{{T: t0.Add(30 * time.Minute), V: 90}}}
	got := SmoothTrailing([]backend.Series{ref}, time.Minute, 4, t0, t0.Add(time.Hour))
	if len(got[0].Points) != 4 || !got[0].Points[0].T.Equal(t0.Add(30*time.Minute)) {
		t.Fatalf("sparse burst: %+v, want 22.5 at 00:30 to 00:33", got[0].Points)
	}
	for _, p := range got[0].Points {
		if p.V != 22.5 {
			t.Errorf("sparse burst: %+v, want 22.5 at 00:30 to 00:33", got[0].Points)
		}
	}
}
