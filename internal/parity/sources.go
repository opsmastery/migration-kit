package parity

import (
	"sort"
	"time"

	"github.com/opsmastery/migration-kit/internal/parity/backend"
)

// FiringsFromRule turns a rule expression's range-query result into firing
// intervals. A step where any series has a point is "active"; a firing is a
// run of active steps that lasts at least forDur, starting when forDur has
// passed (as Prometheus moves an alert from pending to firing) and ending at
// the first inactive step. A run still active at end closes at end.
//
// The result covers the whole rule, any label set; use FiringsByLabels for a
// per-series view.
func FiringsFromRule(series []backend.Series, start, end time.Time, step, forDur time.Duration) []Interval {
	active := map[int64]bool{}
	for _, s := range series {
		for _, p := range s.Points {
			active[p.T.Truncate(step).Unix()] = true
		}
	}
	return runs(active, start, end, step, forDur)
}

// FiringsByLabels is FiringsFromRule per label set.
func FiringsByLabels(series []backend.Series, start, end time.Time, step, forDur time.Duration) map[string][]Interval {
	out := map[string][]Interval{}
	for _, s := range series {
		out[s.Key()] = append(out[s.Key()], FiringsFromRule([]backend.Series{s}, start, end, step, forDur)...)
	}
	return out
}

func runs(active map[int64]bool, start, end time.Time, step, forDur time.Duration) []Interval {
	var out []Interval
	var runStart time.Time
	in := false
	t := start.Truncate(step)
	for ; !t.After(end); t = t.Add(step) {
		if active[t.Unix()] {
			if !in {
				in, runStart = true, t
			}
			continue
		}
		if in {
			out = appendRun(out, runStart, t, forDur)
			in = false
		}
	}
	if in {
		out = appendRun(out, runStart, end, forDur)
	}
	return out
}

func appendRun(out []Interval, start, end time.Time, forDur time.Duration) []Interval {
	fire := start.Add(forDur)
	if fire.Before(end) || (forDur == 0 && !fire.After(end)) {
		out = append(out, Interval{Start: fire, End: end})
	}
	return out
}

// FiringsFromEvents turns a monitor's state changes into firing intervals.
// alertStatuses open a firing (Datadog: "error", or "error" and "warn" when
// the migrated rule is the warning level); any other status closes it. A
// history whose first event in the window is "ok" was in alert at start.
func FiringsFromEvents(events []backend.MonitorEvent, start, end time.Time, alertStatuses ...string) []Interval {
	if len(alertStatuses) == 0 {
		alertStatuses = []string{"error"}
	}
	isAlert := map[string]bool{}
	for _, s := range alertStatuses {
		isAlert[s] = true
	}
	evs := append([]backend.MonitorEvent(nil), events...)
	sort.SliceStable(evs, func(i, j int) bool { return evs[i].T.Before(evs[j].T) })
	var out []Interval
	var open time.Time
	in := false
	for i, e := range evs {
		if e.T.Before(start) || e.T.After(end) {
			continue
		}
		switch {
		case isAlert[e.Status] && !in:
			in, open = true, e.T
		case !isAlert[e.Status] && in:
			out = append(out, Interval{Start: open, End: e.T})
			in = false
		case e.Status == "ok" && !in && i == firstInWindow(evs, start):
			// Recovered before any trigger we saw: it was firing at start.
			// Only "ok" says so; a first "warn" may come from ok.
			out = append(out, Interval{Start: start, End: e.T})
		}
	}
	if in {
		out = append(out, Interval{Start: open, End: end})
	}
	return out
}

func firstInWindow(evs []backend.MonitorEvent, start time.Time) int {
	for i, e := range evs {
		if !e.T.Before(start) {
			return i
		}
	}
	return -1
}
