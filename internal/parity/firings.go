// Package parity proves that migrated assets behave like the originals.
//
// This file compares alert firing history: every old firing must be matched
// by a new one, and the new rule must not be much noisier. Other checks
// (ingest parity, panels, SLOs) live beside it.
package parity

import (
	"sort"
	"time"
)

// Interval is one alert firing.
type Interval struct {
	Start time.Time
	End   time.Time
}

// Rule holds the pass thresholds. Defaults come from the spec.
type Rule struct {
	// MatchWithin is how far apart two firing starts may be to count as the same firing.
	MatchWithin time.Duration
	// MaxExtraFraction is the most unmatched new firings allowed, as a fraction of old firings.
	MaxExtraFraction float64
}

// DefaultRule: every old firing matched within 5 minutes, at most 10% extra.
var DefaultRule = Rule{MatchWithin: 5 * time.Minute, MaxExtraFraction: 0.10}

// Status is the verdict for one alert.
type Status string

// Statuses.
const (
	StatusPass     Status = "pass"
	StatusFail     Status = "fail"
	StatusUnproven Status = "unproven"
)

// Result is the comparison of one alert's old and new firings.
type Result struct {
	Status  Status
	Old     int
	New     int
	Matched int
	// Missed counts old firings with no new match. This is the dangerous case.
	Missed int
	// Extra counts new firings with no old match (noise).
	Extra int
	// ExtraFraction is Extra divided by max(Old, 1).
	ExtraFraction float64
	// MaxDrift is the largest start-time difference among matched pairs.
	MaxDrift time.Duration
}

func abs(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// CompareFirings matches firings one to one by start time and applies the
// rule. An alert that never fired in the window is "unproven", not passed.
func CompareFirings(old, new []Interval, r Rule) Result {
	o := append([]Interval(nil), old...)
	n := append([]Interval(nil), new...)
	sort.Slice(o, func(i, j int) bool { return o[i].Start.Before(o[j].Start) })
	sort.Slice(n, func(i, j int) bool { return n[i].Start.Before(n[j].Start) })

	res := Result{Old: len(o), New: len(n)}
	used := make([]bool, len(n))
	for _, of := range o {
		best, bestDiff := -1, time.Duration(0)
		for j, nf := range n {
			if used[j] {
				continue
			}
			d := abs(nf.Start.Sub(of.Start))
			if d > r.MatchWithin {
				continue
			}
			if best == -1 || d < bestDiff {
				best, bestDiff = j, d
			}
		}
		if best == -1 {
			res.Missed++
			continue
		}
		used[best] = true
		res.Matched++
		if bestDiff > res.MaxDrift {
			res.MaxDrift = bestDiff
		}
	}
	res.Extra = len(n) - res.Matched
	den := res.Old
	if den < 1 {
		den = 1
	}
	res.ExtraFraction = float64(res.Extra) / float64(den)

	switch {
	case res.Old == 0 && res.New == 0:
		res.Status = StatusUnproven
	case res.Old == 0: // new rule fires where the old never did
		res.Status = StatusFail
	case res.Missed > 0 || res.ExtraFraction > r.MaxExtraFraction:
		res.Status = StatusFail
	default:
		res.Status = StatusPass
	}
	return res
}
