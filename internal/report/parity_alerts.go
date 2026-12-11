package report

import (
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"sort"
	"time"
)

//go:embed parity_alerts.html.tmpl
var alertParityHTML string

var alertParityTmpl = template.Must(template.New("parity-alerts").Funcs(template.FuncMap{
	"date": func(t time.Time) string { return t.UTC().Format(time.RFC3339) },
	"pct":  func(f float64) string { return fmt.Sprintf("%.0f%%", f*100) },
}).Parse(alertParityHTML))

// AlertParityRow is one rule's comparison with its Datadog monitor.
type AlertParityRow struct {
	Alert         string
	MonitorID     string
	Status        string // pass, fail or unproven
	Old, New      int
	Matched       int
	Missed, Extra int
	ExtraFraction float64
	MaxDrift      time.Duration
	MissingGroups []string
	ExtraGroups   []string
	Error         string
}

// AlertTest says whether a promtool test was written for an unproven alert.
type AlertTest struct {
	Alert     string
	Generated bool
	Reason    string
}

// AlertParity is the input to the alert parity HTML report: the same data
// the JSON report carries, in plain types so this package stays independent
// of the CLI.
type AlertParity struct {
	Status       string
	Start, End   time.Time // zero when no window was compared
	GeneratedAt  time.Time
	ToolVersion  string
	MatchWithin  time.Duration
	MaxExtraFrac float64
	Rows         []AlertParityRow
	Tests        []AlertTest
}

// Counts is the number of rules per status.
type AlertParityCounts struct{ Total, Pass, Fail, Unproven int }

func (p AlertParity) Counts() AlertParityCounts {
	c := AlertParityCounts{Total: len(p.Rows)}
	for _, r := range p.Rows {
		switch r.Status {
		case "pass":
			c.Pass++
		case "fail":
			c.Fail++
		default:
			c.Unproven++
		}
	}
	return c
}

// HasWindow reports whether firings were compared.
func (p AlertParity) HasWindow() bool { return !p.Start.IsZero() }

// WriteHTML writes a self-contained page like the fidelity report's: inline
// CSS, no scripts, no external requests. Rows are ordered fail, unproven,
// pass, then by alert name, so what needs a human comes first. Unproven is
// shown as its own status and never counted as a pass.
func (p AlertParity) WriteHTML(w io.Writer) error {
	rows := append([]AlertParityRow(nil), p.Rows...)
	rank := map[string]int{"fail": 0, "unproven": 1, "pass": 2}
	sort.SliceStable(rows, func(i, j int) bool {
		ri, rj := rank[rows[i].Status], rank[rows[j].Status]
		if ri != rj {
			return ri < rj
		}
		return rows[i].Alert < rows[j].Alert
	})
	p.Rows = rows
	if err := alertParityTmpl.Execute(w, p); err != nil {
		return fmt.Errorf("report: alert parity html: %w", err)
	}
	return nil
}
