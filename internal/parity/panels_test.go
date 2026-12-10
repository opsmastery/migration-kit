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
