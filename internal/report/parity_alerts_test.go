package report

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func alertParityInput() AlertParity {
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	return AlertParity{
		Status:       "fail",
		Start:        t0,
		End:          t0.Add(14 * 24 * time.Hour),
		GeneratedAt:  t0.Add(15 * 24 * time.Hour),
		ToolVersion:  "1.2.3",
		MatchWithin:  5 * time.Minute,
		MaxExtraFrac: 0.10,
		Rows: []AlertParityRow{
			{Alert: "b_pass", MonitorID: "2", Status: "pass", Old: 4, New: 4, Matched: 4, MaxDrift: 2 * time.Minute},
			{Alert: "a_unproven", MonitorID: "3", Status: "unproven", Error: "no monitor events in the window"},
			{Alert: "c_fail", MonitorID: "1", Status: "fail", Old: 3, New: 1, Matched: 1, Missed: 2, Extra: 0,
				MissingGroups: []string{`{host="web-1"}`}, ExtraGroups: []string{`{host="web-9"}`}},
			{Alert: "a_pass", MonitorID: "4", Status: "pass", Old: 1, New: 2, Matched: 1, Extra: 1, ExtraFraction: 1, MaxDrift: time.Minute},
		},
		Tests: []AlertTest{
			{Alert: "a_unproven", Generated: true},
			{Alert: "d_nofire", Reason: "the expression has no testable threshold"},
		},
	}
}

func TestAlertParityGolden(t *testing.T) {
	var b bytes.Buffer
	if err := alertParityInput().WriteHTML(&b); err != nil {
		t.Fatal(err)
	}
	golden(t, "parity-alerts.html", b.Bytes())
}

// Failures first, then unproven, then passes, each by name; the input is not
// reordered.
func TestAlertParityOrder(t *testing.T) {
	in := alertParityInput()
	var b bytes.Buffer
	if err := in.WriteHTML(&b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	last := -1
	for _, name := range []string{"c_fail", "a_unproven", "a_pass", "b_pass"} {
		i := strings.Index(out, "<code>"+name+"</code>")
		if i < 0 || i < last {
			t.Fatalf("%s out of order (at %d, previous %d)", name, i, last)
		}
		last = i
	}
	if in.Rows[0].Alert != "b_pass" {
		t.Error("WriteHTML reordered the caller's rows")
	}
}

func TestAlertParityCounts(t *testing.T) {
	if c := alertParityInput().Counts(); c != (AlertParityCounts{Total: 4, Pass: 2, Fail: 1, Unproven: 1}) {
		t.Errorf("counts: %+v", c)
	}
}

// Text from monitors and rules is escaped, and the page has no scripts or
// external requests.
func TestAlertParityEscapesAndIsOffline(t *testing.T) {
	in := alertParityInput()
	in.Rows[0].Alert = `<script>alert(1)</script>`
	in.Rows[0].Error = `<img src=x onerror=alert(1)>`
	var b bytes.Buffer
	if err := in.WriteHTML(&b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, bad := range []string{"<script", "<img", "http://", "https://"} {
		if strings.Contains(out, bad) {
			t.Errorf("page contains %q", bad)
		}
	}
}

// Without a window nothing was compared: no table of firings, and the page
// says every rule is unproven.
func TestAlertParityNoWindow(t *testing.T) {
	in := AlertParity{Status: "unproven", GeneratedAt: time.Unix(0, 0), Rows: nil,
		Tests: []AlertTest{{Alert: "x", Generated: true}}}
	var b bytes.Buffer
	if err := in.WriteHTML(&b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if strings.Contains(out, "<th>Old</th>") || !strings.Contains(out, "every rule is unproven") {
		t.Errorf("page:\n%s", out)
	}
}
