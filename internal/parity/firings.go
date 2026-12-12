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
	// MissingGroups are alert groups (label sets) that fired on the old
	// side and never on the new; ExtraGroups the reverse. Set by
	// CompareGroups.
	MissingGroups []string `json:",omitempty"`
	ExtraGroups   []string `json:",omitempty"`
}

func abs(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// CompareFirings matches firings one to one by start time and applies the
// rule. An alert that never fired in the window is "unproven", not passed.
//
// The pairing matches as many firings as possible: old firings in start
// order each take the earliest unused new firing within MatchWithin. Every
// window has the same width, so a new firing passed over now can never
// suit a later old firing better, and this greedy choice is optimal. (Taking
// the nearest new firing instead can strand a later old firing: old at 0
// and 4 minutes, new at -4 and 3.) MaxDrift is for the pairs chosen.
func CompareFirings(old, new []Interval, r Rule) Result {
	o := append([]Interval(nil), old...)
	n := append([]Interval(nil), new...)
	sort.Slice(o, func(i, j int) bool { return o[i].Start.Before(o[j].Start) })
	sort.Slice(n, func(i, j int) bool { return n[i].Start.Before(n[j].Start) })

	res := Result{Old: len(o), New: len(n)}
	used := make([]bool, len(n))
	first := 0 // new firings before this start too early for every later old firing
	for _, of := range o {
		for first < len(n) && n[first].Start.Before(of.Start.Add(-r.MatchWithin)) {
			first++
		}
		best := -1
		for j := first; j < len(n) && !n[j].Start.After(of.Start.Add(r.MatchWithin)); j++ {
			if !used[j] {
				best = j
				break
			}
		}
		if best == -1 {
			res.Missed++
			continue
		}
		used[best] = true
		res.Matched++
		if d := abs(n[best].Start.Sub(of.Start)); d > res.MaxDrift {
			res.MaxDrift = d
		}
	}
	res.Extra = len(n) - res.Matched
	decide(&res, r)
	return res
}

// decide sets ExtraFraction and Status from the counts.
func decide(res *Result, r Rule) {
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
}

// CompareGroups compares a multi-alert's firings group by group: a firing
// for one label set never matches a firing for another. Groups present on
// one side only count as missed or extra firings and are listed. The
// counts add up across groups and the rule applies to the totals.
func CompareGroups(old, new map[string][]Interval, r Rule) Result {
	keys := map[string]bool{}
	for k := range old {
		keys[k] = true
	}
	for k := range new {
		keys[k] = true
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	var res Result
	for _, k := range sorted {
		g := CompareFirings(old[k], new[k], r)
		res.Old += g.Old
		res.New += g.New
		res.Matched += g.Matched
		res.Missed += g.Missed
		res.Extra += g.Extra
		if g.MaxDrift > res.MaxDrift {
			res.MaxDrift = g.MaxDrift
		}
		switch {
		case g.Old > 0 && g.New == 0:
			res.MissingGroups = append(res.MissingGroups, k)
		case g.Old == 0 && g.New > 0:
			res.ExtraGroups = append(res.ExtraGroups, k)
		}
	}
	decide(&res, r)
	return res
}
