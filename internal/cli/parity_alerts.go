package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/opsmastery/migration-kit/internal/parity"
	"github.com/opsmastery/migration-kit/internal/parity/backend"
	"github.com/opsmastery/migration-kit/internal/parity/promtest"
	"github.com/opsmastery/migration-kit/internal/report"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

type alertsFlags struct {
	conn     ddConn
	rules    string
	open     string
	from, to string
	window   time.Duration
	step     time.Duration
	tests    string
	jsonOut  string
	htmlOut  string
}

func parityAlertsCmd() *cobra.Command {
	var f alertsFlags
	cmd := &cobra.Command{
		Use:   "alerts",
		Short: "Compare old and new alert firings over a window",
		Long: `Alerts compares each migrated rule's firings with its Datadog monitor's over a
window (docs/design/parity.md). New firings come from evaluating the rule on
the open backend (--open) with range queries; old firings from the monitor's
events (DATADOG_API_KEY, DATADOG_APP_KEY, DD_SITE). Rules are matched to
monitors by their opsmk_source_id label.

Pass rule: every old firing is matched by a new one starting within 5 minutes,
and new firings with no match are at most 10% of the old ones. An alert that
fired on neither side is unproven.

--tests DIR writes a promtool test file for the unproven alerts (for every
rule when --open is not given, which needs no network).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stop()
			return alertsRun(ctx, f, cmd.OutOrStdout(), os.Getenv, time.Now)
		},
	}
	fl := cmd.Flags()
	f.conn.addFlags(fl)
	fl.StringVar(&f.rules, "rules", "", "Prometheus rule file written by opsmk translate")
	fl.StringVar(&f.open, "open", "", "open backend query URL (Prometheus API)")
	fl.StringVar(&f.from, "from", "", "window start, RFC 3339 (default: --window before --to)")
	fl.StringVar(&f.to, "to", "", "window end, RFC 3339 (default: now)")
	fl.DurationVar(&f.window, "window", 14*24*time.Hour, "window length when --from is not given")
	fl.DurationVar(&f.step, "step", time.Minute, "rule evaluation step")
	fl.StringVar(&f.tests, "tests", "", "write promtool tests for unproven alerts to this directory")
	fl.StringVar(&f.jsonOut, "json", "", "also write the result as JSON to this file")
	fl.StringVar(&f.htmlOut, "html", "", "also write the result as a self-contained HTML report to this file")
	_ = cmd.MarkFlagRequired("rules")
	return cmd
}

// AlertResult is one rule's comparison.
type AlertResult struct {
	Alert     string        `json:"alert"`
	MonitorID string        `json:"monitorId,omitempty"`
	Result    parity.Result `json:"result"`
	Error     string        `json:"error,omitempty"`
}

// AlertsReport is the JSON form of an alerts run.
type AlertsReport struct {
	SchemaVersion string             `json:"schemaVersion"`
	Status        parity.Status      `json:"status"`
	Window        parity.Window      `json:"window"`
	Alerts        []AlertResult      `json:"alerts"`
	Tests         []promtest.Outcome `json:"tests,omitempty"`
}

// htmlReport maps the run's result onto the report package's input.
func (r AlertsReport) htmlReport(at time.Time) report.AlertParity {
	p := report.AlertParity{
		Status:       string(r.Status),
		Start:        r.Window.Start,
		End:          r.Window.End,
		GeneratedAt:  at,
		ToolVersion:  toolVersion(),
		MatchWithin:  parity.DefaultRule.MatchWithin,
		MaxExtraFrac: parity.DefaultRule.MaxExtraFraction,
	}
	for _, a := range r.Alerts {
		p.Rows = append(p.Rows, report.AlertParityRow{
			Alert: a.Alert, MonitorID: a.MonitorID, Status: string(a.Result.Status),
			Old: a.Result.Old, New: a.Result.New, Matched: a.Result.Matched,
			Missed: a.Result.Missed, Extra: a.Result.Extra, ExtraFraction: a.Result.ExtraFraction,
			MaxDrift: a.Result.MaxDrift, MissingGroups: a.Result.MissingGroups,
			ExtraGroups: a.Result.ExtraGroups, Error: a.Error,
		})
	}
	for _, o := range r.Tests {
		p.Tests = append(p.Tests, report.AlertTest{Alert: o.Alert, Generated: o.Generated, Reason: o.Reason})
	}
	return p
}

func parseWindow(from, to string, length time.Duration, now func() time.Time) (parity.Window, error) {
	end := now().UTC().Truncate(time.Minute)
	if to != "" {
		t, err := time.Parse(time.RFC3339, to)
		if err != nil {
			return parity.Window{}, fmt.Errorf("--to: %w", err)
		}
		end = t
	}
	start := end.Add(-length)
	if from != "" {
		t, err := time.Parse(time.RFC3339, from)
		if err != nil {
			return parity.Window{}, fmt.Errorf("--from: %w", err)
		}
		start = t
	}
	if !start.Before(end) {
		return parity.Window{}, errors.New("the window start must be before its end")
	}
	return parity.Window{Start: start, End: end}, nil
}

// datadogBaseOverride replaces the Datadog API base URL in tests.
var datadogBaseOverride string

func datadogQuerier(getenv func(string) string, conn ddConn) (*backend.Datadog, error) {
	api, app := getenv("DATADOG_API_KEY"), getenv("DATADOG_APP_KEY")
	if api == "" || app == "" {
		return nil, errors.New("DATADOG_API_KEY and DATADOG_APP_KEY must be set (read-only keys)")
	}
	site := getenv("DD_SITE")
	if site == "" {
		site = getenv("DATADOG_SITE")
	}
	base, err := conn.base(site)
	if err != nil {
		return nil, err
	}
	if datadogBaseOverride != "" {
		base = datadogBaseOverride
	}
	hc, err := conn.httpClient()
	if err != nil {
		return nil, err
	}
	return &backend.Datadog{BaseURL: base, APIKey: api, AppKey: app, HTTP: hc}, nil
}

func alertsRun(ctx context.Context, f alertsFlags, out io.Writer, getenv func(string) string, now func() time.Time) error {
	data, err := os.ReadFile(f.rules)
	if err != nil {
		return fmt.Errorf("read rules: %w", err)
	}
	rules, err := promtest.ReadRules(data)
	if err != nil {
		return err
	}
	rep := AlertsReport{SchemaVersion: ParitySchema, Alerts: []AlertResult{}}
	var unproven []promtest.Rule
	var b strings.Builder

	if f.open == "" {
		if f.tests == "" {
			return errors.New("give --open to compare firings, or --tests to write tests for every rule")
		}
		unproven = rules
		rep.Status = parity.StatusUnproven
	} else {
		w, err := parseWindow(f.from, f.to, f.window, now)
		if err != nil {
			return err
		}
		rep.Window = w
		dd, err := datadogQuerier(getenv, f.conn)
		if err != nil {
			return err
		}
		prom := &backend.Prometheus{URL: f.open}
		var statuses []parity.Check
		for _, r := range rules {
			ar := AlertResult{Alert: r.Alert, MonitorID: r.Labels["opsmk_source_id"]}
			id, perr := strconv.ParseInt(ar.MonitorID, 10, 64)
			switch {
			case r.Labels["opsmk_source"] != "datadog" || perr != nil:
				ar.Error = "no Datadog monitor id (opsmk_source_id label)"
				ar.Result.Status = parity.StatusUnproven
			default:
				ar.Result, ar.Error = compareAlert(ctx, dd, prom, r, id, w, f.step)
			}
			if ar.Result.Status == parity.StatusUnproven {
				unproven = append(unproven, r)
			}
			statuses = append(statuses, parity.Check{Status: ar.Result.Status})
			rep.Alerts = append(rep.Alerts, ar)
		}
		rep.Status = parity.Overall(statuses)
		counts := map[parity.Status]int{}
		for _, a := range rep.Alerts {
			counts[a.Result.Status]++
		}
		fmt.Fprintf(&b, "Alert parity %s to %s: %d pass, %d fail, %d unproven of %d rules\n",
			w.Start.Format(time.RFC3339), w.End.Format(time.RFC3339), counts[parity.StatusPass], counts[parity.StatusFail], counts[parity.StatusUnproven], len(rules))
		for _, a := range rep.Alerts {
			if a.Result.Status == parity.StatusPass {
				continue
			}
			r := a.Result
			line := fmt.Sprintf("  %-9s %s: old %d, new %d, matched %d, missed %d, extra %d", r.Status, a.Alert, r.Old, r.New, r.Matched, r.Missed, r.Extra)
			if a.Error != "" {
				line += " (" + a.Error + ")"
			}
			b.WriteString(line + "\n")
		}
	}

	if f.tests != "" && len(unproven) > 0 {
		abs, _ := filepath.Abs(f.rules)
		dirAbs, _ := filepath.Abs(f.tests)
		rel, err := filepath.Rel(dirAbs, abs)
		if err != nil {
			rel = abs
		}
		file, outcomes := promtest.Generate(unproven, filepath.ToSlash(rel))
		rep.Tests = outcomes
		data, err := file.Marshal()
		if err != nil {
			return err
		}
		path := filepath.Join(f.tests, "unproven-alerts.test.yaml")
		if err := writeFile(path, data); err != nil {
			return err
		}
		gen := 0
		for _, o := range outcomes {
			if o.Generated {
				gen++
			}
		}
		fmt.Fprintf(&b, "Wrote %s: tests for %d of %d unproven alerts (run: promtool test rules %s).\n", path, gen, len(unproven), path)
		for _, o := range outcomes {
			if !o.Generated {
				fmt.Fprintf(&b, "  no test for %s: %s\n", o.Alert, o.Reason)
			}
		}
	}
	if _, err := io.WriteString(out, b.String()); err != nil {
		return err
	}
	if f.jsonOut != "" {
		data, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return err
		}
		if err := writeFile(f.jsonOut, append(data, '\n')); err != nil {
			return err
		}
	}
	if f.htmlOut != "" {
		at, err := generationTime()
		if err != nil {
			return err
		}
		var page bytes.Buffer
		if err := rep.htmlReport(at).WriteHTML(&page); err != nil {
			return err
		}
		if err := writeFile(f.htmlOut, page.Bytes()); err != nil {
			return err
		}
	}
	if rep.Status == parity.StatusFail {
		return errors.New("alert parity failed")
	}
	return nil
}

// priorLookback is how far before the window compareAlert looks for each
// monitor group's last state, so a group already in alert at the start of
// the window counts as firing.
const priorLookback = 7 * 24 * time.Hour

func compareAlert(ctx context.Context, dd *backend.Datadog, prom backend.Querier, r promtest.Rule, id int64, w parity.Window, step time.Duration) (parity.Result, string) {
	events, err := dd.MonitorEvents(ctx, id, w.Start, w.End)
	if err != nil {
		return parity.Result{Status: parity.StatusUnproven}, err.Error()
	}
	before, err := dd.MonitorEvents(ctx, id, w.Start.Add(-priorLookback), w.Start.Add(-time.Millisecond))
	if err != nil {
		return parity.Result{Status: parity.StatusUnproven}, err.Error()
	}
	statuses := []string{"error"}
	if r.Labels["severity"] == "warning" {
		statuses = append(statuses, "warn")
	}
	series, err := prom.QueryRange(ctx, r.Expr, w.Start, w.End, step)
	if err != nil {
		return parity.Result{Status: parity.StatusUnproven}, err.Error()
	}
	// Tags the rule writes under renamed labels (a mapping pack's host to
	// host_name), so Datadog groups key the same way as the rule's series.
	renames := prometheus.ParseLabels(r.Annotations[prometheus.LabelsAnnotation])
	prior := parity.LastStatus(before, renames)
	byGroup := parity.GroupEvents(events, renames)
	grouped := false
	for k := range byGroup {
		grouped = grouped || k != "{}"
	}
	for k := range prior {
		grouped = grouped || k != "{}"
	}
	var res parity.Result
	if grouped {
		// A multi alert: each Datadog group is compared with the rule's
		// series for the same label set, never with another group's.
		old := map[string][]parity.Interval{}
		for k, evs := range byGroup {
			if fs := parity.FiringsFromHistory(evs, prior[k], w.Start, w.End, statuses...); len(fs) > 0 {
				old[k] = fs
			}
		}
		for k, st := range prior {
			if _, seen := byGroup[k]; !seen {
				if fs := parity.FiringsFromHistory(nil, st, w.Start, w.End, statuses...); len(fs) > 0 {
					old[k] = fs
				}
			}
		}
		res = parity.CompareGroups(old, parity.FiringsByLabels(series, w.Start, w.End, step, r.For), parity.DefaultRule)
	} else {
		old := parity.FiringsFromHistory(byGroup["{}"], prior["{}"], w.Start, w.End, statuses...)
		res = parity.CompareFirings(old, parity.FiringsFromRule(series, w.Start, w.End, step, r.For), parity.DefaultRule)
	}
	if len(events) == 0 && len(before) == 0 && res.New > 0 {
		// No state change in the window or the lookback: the monitor's
		// state is unknown, so the open side's firings prove nothing.
		res.Status = parity.StatusUnproven
		return res, fmt.Sprintf("no monitor events in the window or the %s before it: the old side's state is unknown", priorLookback)
	}
	return res, ""
}
