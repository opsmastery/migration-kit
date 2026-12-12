package parity

import (
	"sort"
	"strings"
	"time"

	"github.com/opsmastery/migration-kit/internal/parity/backend"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

// FiringsFromRule turns a rule expression's range-query result into the
// rule's firing intervals, any label set. As in Prometheus, each label set
// is its own alert instance: a step where the series has a point is
// active, and an instance fires once it has been active for forDur
// (pending to firing) until its first inactive step; a run still active at
// end closes at end. The instances' firings are then merged, so two hosts
// each active for less than forDur never make a firing between them.
func FiringsFromRule(series []backend.Series, start, end time.Time, step, forDur time.Duration) []Interval {
	var all []Interval
	for _, fs := range FiringsByLabels(series, start, end, step, forDur) {
		all = append(all, fs...)
	}
	return mergeIntervals(all)
}

// FiringsByLabels is the firings of each alert instance, keyed by its label
// set without __name__.
func FiringsByLabels(series []backend.Series, start, end time.Time, step, forDur time.Duration) map[string][]Interval {
	active := map[string]map[int64]bool{}
	for _, s := range series {
		k := InstanceKey(s.Labels)
		if active[k] == nil {
			active[k] = map[int64]bool{}
		}
		for _, p := range s.Points {
			active[k][p.T.Truncate(step).Unix()] = true
		}
	}
	out := map[string][]Interval{}
	for k, a := range active {
		if fs := runs(a, start, end, step, forDur); len(fs) > 0 {
			out[k] = fs
		}
	}
	return out
}

// InstanceKey is an alert instance's identity: its labels without
// __name__, rendered as backend.LabelKey does.
func InstanceKey(l map[string]string) string {
	if _, ok := l["__name__"]; !ok {
		return backend.LabelKey(l)
	}
	c := make(map[string]string, len(l))
	for k, v := range l {
		if k != "__name__" {
			c[k] = v
		}
	}
	return backend.LabelKey(c)
}

// mergeIntervals unions overlapping or touching intervals.
func mergeIntervals(in []Interval) []Interval {
	if len(in) == 0 {
		return nil
	}
	s := append([]Interval(nil), in...)
	sort.Slice(s, func(i, j int) bool { return s[i].Start.Before(s[j].Start) })
	out := []Interval{s[0]}
	for _, iv := range s[1:] {
		last := &out[len(out)-1]
		if !iv.Start.After(last.End) {
			if iv.End.After(last.End) {
				last.End = iv.End
			}
			continue
		}
		out = append(out, iv)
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

// FiringsFromHistory is FiringsFromEvents for one alert group whose status
// just before start is known (prior, "" when unknown): a group already in
// alert at start fires from start, and the first-event heuristic is not
// needed.
func FiringsFromHistory(events []backend.MonitorEvent, prior string, start, end time.Time, alertStatuses ...string) []Interval {
	if prior == "" {
		return FiringsFromEvents(events, start, end, alertStatuses...)
	}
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
	in, open := isAlert[prior], start
	for _, e := range evs {
		if e.T.Before(start) || e.T.After(end) {
			continue
		}
		switch {
		case isAlert[e.Status] && !in:
			in, open = true, e.T
		case !isAlert[e.Status] && in:
			out = append(out, Interval{Start: open, End: e.T})
			in = false
		}
	}
	if in {
		out = append(out, Interval{Start: open, End: end})
	}
	return out
}

// FiringsFromEvents turns a monitor's state changes into firing intervals.
// alertStatuses open a firing (Datadog: "error", or "error" and "warn" when
// the migrated rule is the warning level); any other status closes it. A
// history whose first event in the window is "ok" was in alert at start.
// The events must belong to one alert group; see GroupEvents.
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

// GroupKey turns a Datadog monitor group ("host:a,env:prod", as
// backend.MonitorEvent.Group holds it) into the instance key a migrated
// rule's series has for the same group: tag names become label names as
// the translator writes them: renames (tag → label, from a rule's
// opsmk_labels annotation) first, else plain sanitising. A simple alert's
// group, empty or "*" (as the v2 events API gives it), is "{}".
//
// When two tags become the same label with different values ("a-b:1" and
// "a_b:2"), no rule series can stand for the group, and merging it with
// another group would compare the wrong firings. Its key is then the raw
// group under datadog_group, which pairs with nothing, so it is reported
// as a missing group rather than matched.
func GroupKey(group string, renames map[string]string) string {
	l := map[string]string{}
	for _, part := range strings.Split(group, ",") {
		part = strings.TrimSpace(part)
		if part == "" || part == "*" {
			continue
		}
		k, v, _ := strings.Cut(part, ":")
		name, ok := renames[k]
		if !ok {
			name = prometheus.LabelName(k)
		}
		if prev, dup := l[name]; dup && prev != v {
			return backend.LabelKey(map[string]string{"datadog_group": group})
		}
		l[name] = v
	}
	return backend.LabelKey(l)
}

// GroupEvents splits a monitor's events by alert group (GroupKey).
func GroupEvents(events []backend.MonitorEvent, renames map[string]string) map[string][]backend.MonitorEvent {
	out := map[string][]backend.MonitorEvent{}
	for _, e := range events {
		k := GroupKey(e.Group, renames)
		out[k] = append(out[k], e)
	}
	return out
}

// LastStatus is each group's latest status among events (all before the
// window), keyed by GroupKey.
func LastStatus(events []backend.MonitorEvent, renames map[string]string) map[string]string {
	evs := append([]backend.MonitorEvent(nil), events...)
	sort.SliceStable(evs, func(i, j int) bool { return evs[i].T.Before(evs[j].T) })
	out := map[string]string{}
	for _, e := range evs {
		out[GroupKey(e.Group, renames)] = e.Status
	}
	return out
}
