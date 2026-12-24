package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/mapping"
	"github.com/opsmastery/migration-kit/internal/parity"
	"github.com/opsmastery/migration-kit/internal/parity/backend"
	"github.com/opsmastery/migration-kit/internal/source/dynatrace"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

type panelsFlags struct {
	translateFlags
	conn     ddConn
	open     string
	from, to string
	window   time.Duration
	only     []string
	jsonOut  string
}

func parityPanelsCmd() *cobra.Command {
	var f panelsFlags
	cmd := &cobra.Command{
		Use:   "panels",
		Short: "Compare dashboard panel series on both backends",
		Long: `Panels queries every translated dashboard panel on both sides for the same
window and compares the series point by point (docs/design/parity.md): Datadog
through its metrics query API (DATADOG_API_KEY, DATADOG_APP_KEY, DD_SITE), the
open backend through --open.

A panel passes when the median relative difference of its compared points is
under 5%. Below 90% coverage it is unproven; when more than 10% of the Datadog
series have no partner it fails. Template variables take their dashboard
default on both sides (or match everything).

On a Dynatrace snapshot nothing is queried and --open is not needed: opsmk
does not translate DQL yet, so there is no open-side query to compare. A
panel query that reads a key a OneAgent or the platform produces (dt.* or
builtin:*) is reported as limited: a dual-write gateway does not carry those
keys, so parity can never compare it. Every other panel query is unproven.
Neither is a pass.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stop()
			return panelsRun(ctx, f, cmd.OutOrStdout(), os.Getenv, time.Now)
		},
	}
	fl := cmd.Flags()
	fl.StringVarP(&f.input, "input", "i", "snapshot.json", "snapshot file written by opsmk extract")
	f.conn.addFlags(fl)
	fl.StringVar(&f.open, "open", "", "open backend query URL (Prometheus API)")
	fl.StringVar(&f.from, "from", "", "window start, RFC 3339 (default: --window before --to)")
	fl.StringVar(&f.to, "to", "", "window end, RFC 3339 (default: now)")
	fl.DurationVar(&f.window, "window", time.Hour, "window length when --from is not given")
	fl.StringSliceVar(&f.only, "dashboard", nil, "only these dashboards (Datadog ids)")
	fl.StringVar(&f.mappings, "mappings", "", "directory of mapping packs to use instead of the built-in ones")
	fl.BoolVar(&f.noMappings, "no-mappings", false, "use no mapping packs")
	fl.StringVar(&f.strategy, "strategy", "UnderscoreEscapingWithSuffixes", "the backend's OTLP translation strategy")
	fl.DurationVar(&f.step, "step", time.Minute, "comparison step")
	fl.DurationVar(&f.sampleIntv, "sample-interval", time.Minute, "how often the backend receives each series (scrape or OTLP export interval); counter reads cover at least 4")
	fl.StringVar(&f.jsonOut, "json", "", "also write the result as JSON to this file")
	return cmd
}

// PanelReport is one panel target's comparison.
type PanelReport struct {
	Dashboard string `json:"dashboard"`
	Panel     string `json:"panel"`
	Ref       string `json:"ref"`
	Datadog   string `json:"datadogQuery"`
	// DQL is the Dynatrace query of the panel, on a Dynatrace snapshot.
	DQL    string             `json:"dql,omitempty"`
	PromQL string             `json:"promql"`
	Result parity.PanelResult `json:"result"`
	Error  string             `json:"error,omitempty"`
	// SmoothedOver is the range the Datadog side was averaged over to
	// match a widened counter read (COUNTER_RANGE_WIDENED), when it was.
	SmoothedOver string `json:"datadogSmoothedOver,omitempty"`
}

// PanelsReport is the JSON form of a panels run.
type PanelsReport struct {
	SchemaVersion string        `json:"schemaVersion"`
	Status        parity.Status `json:"status"`
	Window        parity.Window `json:"window"`
	Panels        []PanelReport `json:"panels"`
}

var varRef = regexp.MustCompile(`\$([A-Za-z_][A-Za-z0-9_]*)`)

// substitute replaces template variables: in Datadog queries tag:$v becomes
// tag:<default> or is dropped; in PromQL "$v" becomes the default or ".*".
func substituteDatadog(q string, defaults map[string]string) string {
	re := regexp.MustCompile(`([{,]\s*)([A-Za-z0-9_.\-/]+):\$([A-Za-z_][A-Za-z0-9_]*)(\s*)`)
	q = re.ReplaceAllStringFunc(q, func(m string) string {
		s := re.FindStringSubmatch(m)
		if d := defaults[s[3]]; d != "" && d != "*" {
			return s[1] + s[2] + ":" + d + s[4]
		}
		return s[1] + "__drop__" + s[4]
	})
	q = regexp.MustCompile(`,\s*__drop__|__drop__\s*,?`).ReplaceAllString(q, "")
	return strings.ReplaceAll(q, "{}", "{*}")
}

var promStringEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

func substitutePromQL(q string, defaults map[string]string) string {
	return varRef.ReplaceAllStringFunc(q, func(m string) string {
		if d := defaults[m[1:]]; d != "" && d != "*" {
			// A regex inside a quoted PromQL string: escape the regex,
			// then the string literal (\. must be written \\.).
			return promStringEscaper.Replace(regexp.QuoteMeta(d))
		}
		return ".*"
	})
}

// datadogTarget is the Datadog query for a translated target: the query's
// text, or for a formula its query names replaced by their text.
func datadogTarget(p ir.Panel, t prometheus.PanelTarget) (string, bool) {
	if len(p.Formulas) == 0 {
		for _, q := range p.Queries {
			if q.Name == t.Ref {
				return q.Query.Text, true
			}
		}
		return "", false
	}
	text := map[string]string{}
	for _, q := range p.Queries {
		text[q.Name] = q.Query.Text
	}
	out := regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`).ReplaceAllStringFunc(t.Legend, func(name string) string {
		if q, ok := text[name]; ok {
			return "(" + q + ")"
		}
		return name
	})
	return out, true
}

// ownRollupRE matches a trailing .rollup(fn, seconds).
var ownRollupRE = regexp.MustCompile(`\.rollup\(\s*(\w+)\s*,\s*(\d+)\s*\)$`)

// bareRefRE matches a formula that is one query name.
var bareRefRE = regexp.MustCompile(`^\s*[A-Za-z_][A-Za-z0-9_]*\s*$`)

// smoothPlan prepares a widened target's Datadog query for averaging over
// t.Range (pinned to the step) and returns the steps to average, or why it
// cannot be compared like for like.
func smoothPlan(pr *PanelReport, p ir.Panel, t prometheus.PanelTarget, step time.Duration) (int, string) {
	cannot := func(why string) (int, string) {
		return 1, "the translated read is averaged over a wider range (COUNTER_RANGE_WIDENED) and " + why + ", so the two sides cannot be compared point by point"
	}
	if t.Range == 0 {
		return cannot("is not a single counter read")
	}
	if len(p.Formulas) > 0 {
		if !bareRefRE.MatchString(t.Legend) {
			return cannot("comes from a formula")
		}
		pr.Datadog = strings.TrimSuffix(strings.TrimPrefix(pr.Datadog, "("), ")")
	}
	if t.Range%step != 0 {
		return 1, fmt.Sprintf("the translated read averages over %s, not a whole number of %s steps; rerun with a --step that divides it", t.Range, step)
	}
	sec := int(step.Seconds())
	if m := ownRollupRE.FindStringSubmatch(pr.Datadog); m != nil {
		if m[1] != t.RangeRollup || m[2] != strconv.Itoa(sec) {
			return cannot("the query sets its own rollup interval")
		}
	} else if strings.Contains(pr.Datadog, ".rollup(") {
		return cannot("the query sets its own rollup")
	} else {
		pr.Datadog = fmt.Sprintf("%s.rollup(%s, %d)", pr.Datadog, t.RangeRollup, sec)
	}
	pr.SmoothedOver = t.Range.String()
	return int(t.Range / step), ""
}

func panelsRun(ctx context.Context, f panelsFlags, out io.Writer, getenv func(string) string, now func() time.Time) error {
	w, err := parseWindow(f.from, f.to, f.window, now)
	if err != nil {
		return err
	}
	snap, err := readSnapshot(f.input)
	if err != nil {
		return err
	}
	if snap.Vendor == dynatrace.Vendor {
		return dynatracePanels(snap, f, w, out)
	}
	if f.open == "" {
		return errors.New(`required flag(s) "open" not set`)
	}
	set, _, err := loadMappings(f.translateFlags)
	if err != nil {
		return err
	}
	namer, err := namerFor(set, snap.Vendor, f.strategy)
	if err != nil {
		return err
	}
	dd, err := datadogQuerier(getenv, f.conn)
	if err != nil {
		return err
	}
	prom := &backend.Prometheus{URL: f.open}
	only := map[string]bool{}
	for _, id := range f.only {
		only[id] = true
	}
	rule := parity.DefaultPanelRule
	rule.Step = f.step
	rep := PanelsReport{SchemaVersion: ParitySchema, Window: w, Panels: []PanelReport{}}
	var statuses []parity.Check
	for _, a := range snap.Assets {
		// Dashboards marked retire by opsmk prune are not migrated, so
		// there is nothing on the open side to compare.
		if a.Kind != ir.KindDashboard || a.Grade == ir.GradeRetire || (len(only) > 0 && !only[a.Origin.ID]) {
			continue
		}
		tr, err := prometheus.TranslateDashboard(a, prometheus.Options{Names: namer, Step: f.step, SampleInterval: f.sampleIntv})
		if err != nil {
			return err
		}
		defaults := map[string]string{}
		for _, v := range a.Variables {
			defaults[v.Name] = v.Default
		}
		var walk func([]prometheus.TranslatedPanel)
		walk = func(tps []prometheus.TranslatedPanel) {
			for _, tp := range tps {
				walk(tp.Children)
				for _, t := range tp.Result.Targets {
					pr := PanelReport{Dashboard: a.Title, Panel: tp.Panel.Title, Ref: t.Ref, PromQL: substitutePromQL(t.Expr, defaults)}
					ddq, ok := datadogTarget(tp.Panel, t)
					if !ok {
						pr.Error, pr.Result.Status = "no Datadog query for the target", parity.StatusUnproven
					} else {
						pr.Datadog = substituteDatadog(ddq, defaults)
						// A widened read averages over R; the Datadog side
						// must be averaged the same way, or the target is
						// unproven, never a false fail.
						k, why := 1, ""
						if t.Widened {
							k, why = smoothPlan(&pr, tp.Panel, t, f.step)
						}
						if why != "" {
							pr.Error, pr.Result.Status = why, parity.StatusUnproven
							statuses = append(statuses, parity.Check{Status: pr.Result.Status})
							rep.Panels = append(rep.Panels, pr)
							continue
						}
						old, err1 := dd.QueryRange(ctx, pr.Datadog, w.Start.Add(-time.Duration(k-1)*f.step), w.End, f.step)
						if err1 == nil && k > 1 {
							old = parity.SmoothTrailing(old, f.step, k, w.Start, w.End)
						}
						nw, err2 := prom.QueryRange(ctx, pr.PromQL, w.Start, w.End, f.step)
						switch {
						case err1 != nil:
							pr.Error, pr.Result.Status = err1.Error(), parity.StatusUnproven
						case err2 != nil:
							pr.Error, pr.Result.Status = err2.Error(), parity.StatusUnproven
						default:
							if named, err := promLabelNames(old, t.Labels); err != nil {
								pr.Error, pr.Result.Status = err.Error(), parity.StatusUnproven
							} else {
								pr.Result = parity.ComparePanel(named, nw, rule)
							}
						}
					}
					statuses = append(statuses, parity.Check{Status: pr.Result.Status})
					rep.Panels = append(rep.Panels, pr)
				}
			}
		}
		walk(tr.Panels)
	}
	if len(rep.Panels) == 0 {
		return errors.New("no translated panel targets to compare")
	}
	rep.Status = parity.Overall(statuses)
	counts := map[parity.Status]int{}
	for _, p := range rep.Panels {
		counts[p.Result.Status]++
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Panel parity %s to %s: %d pass, %d fail, %d unproven of %d panel queries\n",
		w.Start.Format(time.RFC3339), w.End.Format(time.RFC3339), counts[parity.StatusPass], counts[parity.StatusFail], counts[parity.StatusUnproven], len(rep.Panels))
	for _, p := range rep.Panels {
		if p.Result.Status == parity.StatusPass {
			continue
		}
		why := p.Result.Reason
		if p.Error != "" {
			why = p.Error
		}
		fmt.Fprintf(&b, "  %-9s %s / %s [%s]: median %.1f%%, coverage %.0f%%: %s\n", p.Result.Status, p.Dashboard, p.Panel, p.Ref,
			p.Result.MedianRelDiff*100, p.Result.Coverage*100, why)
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
	if rep.Status == parity.StatusFail {
		return errors.New("panel parity failed")
	}
	return nil
}

// namerFor builds the metric namer translate uses, so panel queries match
// the translated dashboards.
func namerFor(set *mapping.Set, vendor, strategy string) (prometheus.NameMapper, error) {
	if set == nil {
		var err error
		if set, err = mapping.NewSet(); err != nil {
			return nil, err
		}
	}
	return set.Namer(vendor, mapping.Strategy(strategy), prometheus.SanitisingMapper{})
}

// promLabelNames renames Datadog series labels as the translator named
// them: the target's own renames (host becomes host_name under a mapping
// pack), else plain sanitising (k8s-pod becomes k8s_pod), so both sides
// pair by the same keys. Two labels that end up with the same name and
// different values cannot be paired honestly, so that is an error, not a
// pick: the caller marks the panel unproven.
func promLabelNames(ss []backend.Series, renames map[string]string) ([]backend.Series, error) {
	out := make([]backend.Series, len(ss))
	for i, s := range ss {
		keys := make([]string, 0, len(s.Labels))
		for k := range s.Labels {
			keys = append(keys, k)
		}
		sort.Strings(keys) // a fixed order, so a collision is reported the same way every run
		l := make(map[string]string, len(s.Labels))
		from := make(map[string]string, len(s.Labels)) // new label name -> Datadog tag
		for _, k := range keys {
			name, ok := renames[k]
			if !ok {
				name = prometheus.LabelName(k)
			}
			if prev, dup := from[name]; dup && l[name] != s.Labels[k] {
				return nil, fmt.Errorf("the Datadog tags %q and %q both become label %q with different values, so the series cannot be paired", prev, k, name)
			}
			from[name] = k
			l[name] = s.Labels[k]
		}
		out[i] = backend.Series{Labels: l, Points: s.Points}
	}
	return out, nil
}
