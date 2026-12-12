package parity

import (
	"testing"
	"time"

	"github.com/opsmastery/migration-kit/internal/parity/backend"
)

func at(m int) time.Time { return p0.Add(time.Duration(m) * time.Minute) }

// activeSeries has a point at each listed minute.
func activeSeries(labels map[string]string, minutes ...int) backend.Series {
	s := backend.Series{Labels: labels}
	for _, m := range minutes {
		s.Points = append(s.Points, backend.Point{T: at(m), V: 1})
	}
	return s
}

func span(a, b int) []int {
	var out []int
	for m := a; m <= b; m++ {
		out = append(out, m)
	}
	return out
}

func TestFiringsFromRule(t *testing.T) {
	end := at(60)
	s := activeSeries(nil, append(span(10, 19), span(40, 41)...)...)
	got := FiringsFromRule([]backend.Series{s}, p0, end, time.Minute, 0)
	want := []Interval{{at(10), at(20)}, {at(40), at(42)}}
	if !equalIntervals(got, want) {
		t.Errorf("for 0: %v, want %v", got, want)
	}
	// for: 5m drops the 2-minute blip and delays the first firing.
	got = FiringsFromRule([]backend.Series{s}, p0, end, time.Minute, 5*time.Minute)
	want = []Interval{{at(15), at(20)}}
	if !equalIntervals(got, want) {
		t.Errorf("for 5m: %v, want %v", got, want)
	}
	// Still active at the end of the window.
	got = FiringsFromRule([]backend.Series{activeSeries(nil, span(50, 60)...)}, p0, end, time.Minute, 0)
	if !equalIntervals(got, []Interval{{at(50), end}}) {
		t.Errorf("open: %v", got)
	}
	// Two hosts overlapping are one rule-level firing, two per-label ones.
	a, b := activeSeries(map[string]string{"host": "a"}, span(10, 14)...), activeSeries(map[string]string{"host": "b"}, span(12, 18)...)
	if got := FiringsFromRule([]backend.Series{a, b}, p0, end, time.Minute, 0); !equalIntervals(got, []Interval{{at(10), at(19)}}) {
		t.Errorf("rule level: %v", got)
	}
	if by := FiringsByLabels([]backend.Series{a, b}, p0, end, time.Minute, 0); len(by) != 2 {
		t.Errorf("by labels: %v", by)
	}
}

func TestFiringsFromEvents(t *testing.T) {
	end := at(60)
	ev := func(m int, s string) backend.MonitorEvent { return backend.MonitorEvent{T: at(m), Status: s} }
	got := FiringsFromEvents([]backend.MonitorEvent{ev(30, "ok"), ev(5, "ok"), ev(10, "error"), ev(20, "ok"), ev(45, "error")}, p0, end)
	// 5 ok first: recovered before any trigger, so firing from the start.
	want := []Interval{{p0, at(5)}, {at(10), at(20)}, {at(45), end}}
	if !equalIntervals(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	// warn opens a firing only when asked.
	w := []backend.MonitorEvent{ev(10, "warn"), ev(20, "ok")}
	if got := FiringsFromEvents(w, p0, end); len(got) != 0 {
		t.Errorf("warn at critical level: %v", got)
	}
	if got := FiringsFromEvents(w, p0, end, "error", "warn"); !equalIntervals(got, []Interval{{at(10), at(20)}}) {
		t.Errorf("warn at warning level: %v", got)
	}
}

// Known answers: rule firings from a range query against a Datadog event
// history, through CompareFirings.
func TestAlertParityKnownAnswers(t *testing.T) {
	end := at(120)
	ev := func(m int, s string) backend.MonitorEvent { return backend.MonitorEvent{T: at(m), Status: s} }
	old := FiringsFromEvents([]backend.MonitorEvent{ev(10, "error"), ev(20, "ok"), ev(60, "error"), ev(70, "ok")}, p0, end)
	cases := []struct {
		name  string
		new   backend.Series
		want  Status
		drift time.Duration
	}{
		{"same times", activeSeries(nil, append(span(10, 19), span(60, 69)...)...), StatusPass, 0},
		{"4 minutes late", activeSeries(nil, append(span(14, 23), span(64, 73)...)...), StatusPass, 4 * time.Minute},
		{"6 minutes late misses", activeSeries(nil, append(span(16, 25), span(66, 75)...)...), StatusFail, 0},
		{"second firing missed", activeSeries(nil, span(10, 19)...), StatusFail, 0},
		{"extra firing is noise", activeSeries(nil, append(append(span(10, 19), span(60, 69)...), span(100, 105)...)...), StatusFail, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := CompareFirings(old, FiringsFromRule([]backend.Series{c.new}, p0, end, time.Minute, 0), DefaultRule)
			if got.Status != c.want || (c.want == StatusPass && got.MaxDrift != c.drift) {
				t.Errorf("%+v", got)
			}
		})
	}
	if got := CompareFirings(nil, FiringsFromRule(nil, p0, end, time.Minute, 0), DefaultRule); got.Status != StatusUnproven {
		t.Errorf("never fired: %s", got.Status)
	}
}

func equalIntervals(a, b []Interval) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !a[i].Start.Equal(b[i].Start) || !a[i].End.Equal(b[i].End) {
			return false
		}
	}
	return true
}

// for: applies to each alert instance: two hosts each active for 3 minutes
// in a row never make a 5-minute firing between them.
func TestForAppliesPerInstance(t *testing.T) {
	a := activeSeries(map[string]string{"host": "a"}, span(10, 12)...)
	b := activeSeries(map[string]string{"host": "b"}, span(13, 15)...)
	if got := FiringsFromRule([]backend.Series{a, b}, p0, at(60), time.Minute, 5*time.Minute); len(got) != 0 {
		t.Errorf("got %v, want no firing", got)
	}
	// Overlapping instance firings merge into one rule-level firing.
	c := activeSeries(map[string]string{"host": "c", "__name__": "x"}, span(20, 30)...)
	d := activeSeries(map[string]string{"host": "d"}, span(25, 35)...)
	got := FiringsFromRule([]backend.Series{c, d}, p0, at(60), time.Minute, 0)
	if want := []Interval{{at(20), at(36)}}; !equalIntervals(got, want) {
		t.Errorf("merged %v, want %v", got, want)
	}
	by := FiringsByLabels([]backend.Series{c}, p0, at(60), time.Minute, 0)
	if _, ok := by[`{host="c"}`]; !ok {
		t.Errorf("instance key keeps __name__: %v", by)
	}
}

// A firing for host a is never matched by one for host b.
func TestCompareGroups(t *testing.T) {
	old := map[string][]Interval{`{host="a"}`: {{at(10), at(20)}}}
	nw := map[string][]Interval{`{host="b"}`: {{at(10), at(20)}}}
	r := CompareGroups(old, nw, DefaultRule)
	if r.Status != StatusFail || r.Missed != 1 || r.Extra != 1 {
		t.Errorf("different hosts: %+v", r)
	}
	if len(r.MissingGroups) != 1 || len(r.ExtraGroups) != 1 {
		t.Errorf("groups: missing %v extra %v", r.MissingGroups, r.ExtraGroups)
	}
	nw = map[string][]Interval{`{host="a"}`: {{at(12), at(20)}}}
	if r := CompareGroups(old, nw, DefaultRule); r.Status != StatusPass || r.Matched != 1 {
		t.Errorf("same host: %+v", r)
	}
}

func TestGroupKeyRenames(t *testing.T) {
	if got := GroupKey("host:a,k8s-pod:p", map[string]string{"host": "host_name"}); got != `{host_name="a",k8s_pod="p"}` {
		t.Errorf("got %s", got)
	}
}

func TestGroupKey(t *testing.T) {
	for in, want := range map[string]string{
		"":                       "{}",
		"*":                      "{}", // a simple monitor, as the v2 events API reports it
		"host:a":                 `{host="a"}`,
		"k8s-pod:p1,env:prod":    `{env="prod",k8s_pod="p1"}`,
		"availability-zone:us-1": `{availability_zone="us-1"}`,
	} {
		if got := GroupKey(in, nil); got != want {
			t.Errorf("GroupKey(%q) = %s, want %s", in, got, want)
		}
	}
}

// A monitor already in alert before the window, with no events inside it,
// fired for the whole window; one that was ok did not fire.
func TestFiringsFromHistory(t *testing.T) {
	if got := FiringsFromHistory(nil, "error", p0, at(60)); !equalIntervals(got, []Interval{{p0, at(60)}}) {
		t.Errorf("prior error: %v", got)
	}
	if got := FiringsFromHistory(nil, "ok", p0, at(60)); len(got) != 0 {
		t.Errorf("prior ok: %v", got)
	}
	ev := []backend.MonitorEvent{{T: at(5), Status: "ok"}, {T: at(30), Status: "error"}}
	got := FiringsFromHistory(ev, "error", p0, at(60))
	if want := []Interval{{p0, at(5)}, {at(30), at(60)}}; !equalIntervals(got, want) {
		t.Errorf("history: %v, want %v", got, want)
	}
}

// Two tags that become one label with different values must not merge two
// groups into one; equal values are the same group.
func TestGroupKeyCollision(t *testing.T) {
	a, b := GroupKey("a-b:1,a_b:2", nil), GroupKey("a-b:2,a_b:2", nil)
	if a == b {
		t.Fatalf("two different groups share key %s", a)
	}
	if a != `{datadog_group="a-b:1,a_b:2"}` {
		t.Errorf("got %s", a)
	}
	if got := GroupKey("a-b:2,a_b:2", nil); got != `{a_b="2"}` {
		t.Errorf("equal values: got %s", got)
	}
}
