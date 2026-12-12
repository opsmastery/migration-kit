package parity

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

func fire(minutes ...int) []Interval {
	out := make([]Interval, len(minutes))
	for i, m := range minutes {
		s := t0.Add(time.Duration(m) * time.Minute)
		out[i] = Interval{Start: s, End: s.Add(10 * time.Minute)}
	}
	return out
}

func TestCompareFirings(t *testing.T) {
	cases := []struct {
		name        string
		old, new    []Interval
		want        Status
		missed, ext int
		drift       time.Duration
	}{
		{"identical", fire(0, 60, 120), fire(0, 60, 120), StatusPass, 0, 0, 0},
		{"drift within tolerance", fire(0, 60), fire(3, 58), StatusPass, 0, 0, 3 * time.Minute},
		{"drift beyond tolerance is a miss plus an extra", fire(0), fire(6), StatusFail, 1, 1, 0},
		{"missed firing fails", fire(0, 60), fire(0), StatusFail, 1, 0, 0},
		{"one extra in ten passes", fire(0, 10, 20, 30, 40, 50, 60, 70, 80, 90),
			fire(0, 10, 20, 30, 40, 50, 60, 70, 80, 90, 500), StatusPass, 0, 1, 0},
		{"two extra in ten fails", fire(0, 10, 20, 30, 40, 50, 60, 70, 80, 90),
			fire(0, 10, 20, 30, 40, 50, 60, 70, 80, 90, 500, 600), StatusFail, 0, 2, 0},
		{"never fired anywhere is unproven", nil, nil, StatusUnproven, 0, 0, 0},
		{"new fires where old never did", nil, fire(5), StatusFail, 0, 1, 0},
		{"old fired, new silent", fire(5), nil, StatusFail, 1, 0, 0},
	}
	for _, c := range cases {
		got := CompareFirings(c.old, c.new, DefaultRule)
		if got.Status != c.want || got.Missed != c.missed || got.Extra != c.ext || got.MaxDrift != c.drift {
			t.Errorf("%s: got %+v; want status=%s missed=%d extra=%d drift=%v",
				c.name, got, c.want, c.missed, c.ext, c.drift)
		}
	}
}

func TestMatchingIsOneToOne(t *testing.T) {
	// Two old firings close together must not both match the same new firing.
	got := CompareFirings(fire(0, 2), fire(1), DefaultRule)
	if got.Matched != 1 || got.Missed != 1 || got.Status != StatusFail {
		t.Errorf("one new firing matched two old ones: %+v", got)
	}
}

// Taking the nearest new firing first would match old 0 with new 3 and
// leave old 4 with nothing in range; both pair (0 with -4, 4 with 3).
func TestMatchingIsMaximal(t *testing.T) {
	got := CompareFirings(fire(0, 4), fire(3, -4), DefaultRule)
	if got.Matched != 2 || got.Missed != 0 || got.Extra != 0 || got.Status != StatusPass {
		t.Errorf("want both firings matched: %+v", got)
	}
}

// Against a brute-force maximum over every pairing, on random small cases.
func TestMatchingAgainstBruteForce(t *testing.T) {
	rng := uint64(1)
	next := func(n int) int { rng = rng*6364136223846793005 + 1442695040888963407; return int(rng>>33) % n }
	var best func(o, n []Interval, used []bool) int
	best = func(o, n []Interval, used []bool) int {
		if len(o) == 0 {
			return 0
		}
		top := best(o[1:], n, used) // leave o[0] unmatched
		for j := range n {
			if !used[j] && abs(n[j].Start.Sub(o[0].Start)) <= DefaultRule.MatchWithin {
				used[j] = true
				if v := 1 + best(o[1:], n, used); v > top {
					top = v
				}
				used[j] = false
			}
		}
		return top
	}
	for i := 0; i < 2000; i++ {
		var om, nm []int
		for k := next(6); k > 0; k-- {
			om = append(om, next(30))
		}
		for k := next(6); k > 0; k-- {
			nm = append(nm, next(30))
		}
		o, n := fire(om...), fire(nm...)
		sorted := append([]Interval(nil), o...)
		sortIntervals(sorted)
		want := best(sorted, n, make([]bool, len(n)))
		if got := CompareFirings(o, n, DefaultRule); got.Matched != want {
			t.Fatalf("old %v new %v: matched %d, maximum is %d", om, nm, got.Matched, want)
		}
	}
}

func sortIntervals(s []Interval) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j].Start.Before(s[j-1].Start); j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func TestCompareDoesNotMutateInputs(t *testing.T) {
	old, nw := fire(60, 0), fire(0, 60)
	first := old[0].Start
	CompareFirings(old, nw, DefaultRule)
	if !old[0].Start.Equal(first) {
		t.Error("input slice was reordered")
	}
}
