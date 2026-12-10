package parity

import (
	"math"
	"sort"
	"time"

	"github.com/opsmastery/migration-kit/internal/parity/backend"
)

// PanelRule holds the panel parity thresholds (docs/design/parity.md).
type PanelRule struct {
	// MaxMedianRelDiff is the largest median relative difference that passes.
	MaxMedianRelDiff float64
	// MinCoverage is the share of reference points that must be compared;
	// below it the panel is unproven.
	MinCoverage float64
	// MaxUnpaired is the largest share of reference series with no partner.
	MaxUnpaired float64
	// Step is the alignment grid.
	Step time.Duration
}

// DefaultPanelRule: median under 5% (spec), 90% coverage, 10% unpaired, 1m grid.
var DefaultPanelRule = PanelRule{MaxMedianRelDiff: 0.05, MinCoverage: 0.90, MaxUnpaired: 0.10, Step: time.Minute}

// PanelResult is one panel target's comparison.
type PanelResult struct {
	Status        Status   `json:"status"`
	RefSeries     int      `json:"refSeries"`
	OtherSeries   int      `json:"otherSeries"`
	Paired        int      `json:"paired"`
	UnpairedRef   []string `json:"unpairedRef,omitempty"`
	UnpairedOther []string `json:"unpairedOther,omitempty"`
	RefPoints     int      `json:"refPoints"`
	Compared      int      `json:"compared"`
	Coverage      float64  `json:"coverage"`
	MedianRelDiff float64  `json:"medianRelDiff"`
	P95RelDiff    float64  `json:"p95RelDiff"`
	Reason        string   `json:"reason,omitempty"`
}

// RelDiff is |a-b| / max(|a|,|b|), and 0 when both are 0.
func RelDiff(a, b float64) float64 {
	m := math.Max(math.Abs(a), math.Abs(b))
	if m == 0 {
		return 0
	}
	return math.Abs(a-b) / m
}

func align(ps []backend.Point, step time.Duration) map[int64]float64 {
	out := map[int64]float64{}
	for _, p := range ps {
		if math.IsNaN(p.V) || math.IsInf(p.V, 0) {
			continue
		}
		out[p.T.Truncate(step).Unix()] = p.V
	}
	return out
}

// ComparePanel compares one panel target's series on the reference (old)
// side with the other (new) side. Series pair by label set; the caller
// renames labels first so both sides use the same names.
func ComparePanel(ref, other []backend.Series, r PanelRule) PanelResult {
	if r.Step <= 0 {
		r.Step = time.Minute
	}
	res := PanelResult{RefSeries: len(ref), OtherSeries: len(other)}
	om := map[string]backend.Series{}
	for _, s := range other {
		om[s.Key()] = s
	}
	used := map[string]bool{}
	var diffs []float64
	for _, s := range ref {
		a := align(s.Points, r.Step)
		res.RefPoints += len(a)
		o, ok := om[s.Key()]
		if !ok && len(ref) == 1 && len(other) == 1 && (len(s.Labels) == 0 || len(other[0].Labels) == 0) {
			// One series each, one of them unlabelled: an aggregate
			// without grouping can carry no labels on one side and a
			// scope on the other. Two different label sets never pair.
			o, ok = other[0], true
		}
		if !ok {
			res.UnpairedRef = append(res.UnpairedRef, s.Key())
			continue
		}
		used[o.Key()] = true
		res.Paired++
		b := align(o.Points, r.Step)
		for t, v := range a {
			if w, ok := b[t]; ok {
				diffs = append(diffs, RelDiff(v, w))
			}
		}
	}
	for _, s := range other {
		if !used[s.Key()] {
			res.UnpairedOther = append(res.UnpairedOther, s.Key())
		}
	}
	sort.Strings(res.UnpairedRef)
	sort.Strings(res.UnpairedOther)
	res.Compared = len(diffs)
	if res.RefPoints > 0 {
		res.Coverage = float64(res.Compared) / float64(res.RefPoints)
	}
	if len(diffs) > 0 {
		sort.Float64s(diffs)
		res.MedianRelDiff = quantile(diffs, 0.5)
		res.P95RelDiff = quantile(diffs, 0.95)
	}
	switch {
	case res.RefPoints == 0:
		res.Status, res.Reason = StatusUnproven, "the reference side has no data in the window"
	case len(ref) > 0 && float64(len(res.UnpairedRef))/float64(len(ref)) > r.MaxUnpaired:
		res.Status, res.Reason = StatusFail, "too many reference series have no partner on the other side"
	case res.Coverage < r.MinCoverage:
		res.Status, res.Reason = StatusUnproven, "too few points could be compared"
	case res.MedianRelDiff >= r.MaxMedianRelDiff:
		res.Status, res.Reason = StatusFail, "median relative difference over the threshold"
	default:
		res.Status = StatusPass
	}
	return res
}

func quantile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	i := int(math.Ceil(q*float64(len(sorted)))) - 1
	if i < 0 {
		i = 0
	}
	return sorted[i]
}

// SmoothTrailing replaces each series with the mean over the k steps
// ending at each step in [from, to], a missing step counting as zero
// (Datadog sends no point for an interval with no events). A step gets a
// point when its window holds at least one, so the k-1 steps after a
// burst are there too. The translated side of a widened counter read
// (rate over R, times the step) is the per-step value averaged over R;
// averaging the reference side over the same k = R/step steps compares
// like with like. Query the reference side from from-(k-1)*step so the
// first points have their full window.
func SmoothTrailing(series []backend.Series, step time.Duration, k int, from, to time.Time) []backend.Series {
	if k < 1 {
		k = 1
	}
	sec := int64(step / time.Second)
	if sec < 1 {
		sec = 1
	}
	out := make([]backend.Series, 0, len(series))
	for _, s := range series {
		byT := align(s.Points, step)
		ns := backend.Series{Labels: s.Labels}
		for t := from.Truncate(step).Unix(); t <= to.Unix(); t += sec {
			sum, seen := 0.0, false
			for i := int64(0); i < int64(k); i++ {
				if v, ok := byT[t-i*sec]; ok {
					sum, seen = sum+v, true
				}
			}
			if seen {
				ns.Points = append(ns.Points, backend.Point{T: time.Unix(t, 0).UTC(), V: sum / float64(k)})
			}
		}
		out = append(out, ns)
	}
	return out
}
