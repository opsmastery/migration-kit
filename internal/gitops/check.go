package gitops

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/report"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

// ParitySchema is the schemaVersion of opsmk parity JSON results.
const ParitySchema = "opsmk.dev/parity/v1alpha1"

// Layout of a migration repo: the folder opsmk translate writes, plus the
// parity results the team commits next to it.
const (
	ReportFile = "report/fidelity.json"
	RulesDir   = "prometheus"
	// LokiDir holds the Loki ruler file for log monitors.
	LokiDir    = "loki"
	PersesDir  = "perses"
	GrafanaDir = "grafana"
	OpenSLODir = "openslo"
	ParityDir  = "parity"
)

// Policy sets what the check requires beyond a consistent repo.
type Policy struct {
	RequireParity bool    // every translated monitor needs alert parity evidence
	MinAuto       float64 // minimum share of exact+approximate assets (0 to 1)
	MaxManual     int     // maximum manual assets; negative: no limit
}

// Severity of a finding.
type Severity string

// Severities.
const (
	SevError   Severity = "error"
	SevWarning Severity = "warning"
)

// Finding is one problem found.
type Finding struct {
	Severity Severity `json:"severity"`
	Path     string   `json:"path"`
	Message  string   `json:"message"`
}

// Result is the outcome of a check.
type Result struct {
	SchemaVersion string    `json:"schemaVersion"`
	OK            bool      `json:"ok"`
	Assets        int       `json:"assets"`
	Rules         int       `json:"rules"`
	Dashboards    int       `json:"dashboards"`
	SLOs          int       `json:"slos"`
	ParityFiles   int       `json:"parityFiles"`
	Findings      []Finding `json:"findings"`
}

// CheckSchema is the schemaVersion of a check result.
const CheckSchema = "opsmk.dev/check/v1alpha1"

type checker struct {
	root string
	// fsys reads every file: through os.Root, a symlink a pull request
	// commits cannot lead outside the repository.
	fsys *os.Root
	res  Result
}

// oneLine keeps a finding on one line: messages quote report text (asset
// titles), and a line break in one must not start a line that reads as
// another finding.
var oneLine = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")

func (c *checker) add(sev Severity, path, format string, args ...any) {
	c.res.Findings = append(c.res.Findings, Finding{Severity: sev, Path: oneLine.Replace(path), Message: oneLine.Replace(fmt.Sprintf(format, args...))})
}

// Check checks a migration repo offline: it reads files only.
func Check(root string, p Policy) (Result, error) {
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return Result{}, fmt.Errorf("check: %s is not a directory", root)
	}
	fsys, err := os.OpenRoot(root)
	if err != nil {
		return Result{}, fmt.Errorf("check: %w", err)
	}
	defer func() { _ = fsys.Close() }()
	c := &checker{root: root, fsys: fsys, res: Result{SchemaVersion: CheckSchema, Findings: []Finding{}}}
	rep, ok := c.report()
	if ok {
		rules := c.rules(rep)
		c.dashboards(rep)
		c.slos(rep)
		c.parity(rep, rules, p)
		c.policy(rep, p)
	}
	sort.SliceStable(c.res.Findings, func(i, j int) bool {
		a, b := c.res.Findings[i], c.res.Findings[j]
		if a.Severity != b.Severity {
			return a.Severity == SevError
		}
		return a.Path < b.Path
	})
	c.res.OK = true
	for _, f := range c.res.Findings {
		if f.Severity == SevError {
			c.res.OK = false
		}
	}
	return c.res, nil
}

// listed checks that a file the report lists for an asset exists. The
// report may come from an untrusted pull request, so a path that leaves
// the repository is an error and is never opened.
func (c *checker) listed(p, kind, id string) {
	if !filepath.IsLocal(filepath.FromSlash(p)) {
		c.add(SevError, p, "the report lists a path outside the repository for %s %s", kind, id)
		return
	}
	if _, ok := c.read(p); !ok {
		c.add(SevError, p, "missing: the report lists it for %s %s", kind, id)
	}
}

func (c *checker) read(rel string) ([]byte, bool) {
	data, err := c.fsys.ReadFile(filepath.FromSlash(rel))
	if err != nil {
		return nil, false
	}
	return data, true
}

// readPath reads a file found under the repository (by glob or walk)
// through fsys.
func (c *checker) readPath(path string) ([]byte, error) {
	return c.fsys.ReadFile(mustRel(c.root, path))
}

func (c *checker) report() (report.Fidelity, bool) {
	var rep report.Fidelity
	data, ok := c.read(ReportFile)
	if !ok {
		c.add(SevError, ReportFile, "missing: run opsmk translate and commit its output")
		return rep, false
	}
	if err := json.Unmarshal(data, &rep); err != nil {
		c.add(SevError, ReportFile, "does not parse: %v", err)
		return rep, false
	}
	if rep.SchemaVersion != report.SchemaVersion {
		c.add(SevError, ReportFile, "schemaVersion %q, want %q", rep.SchemaVersion, report.SchemaVersion)
		return rep, false
	}
	c.res.Assets = len(rep.Rows)
	seen := map[string]bool{}
	counts := map[ir.Grade]int{}
	for _, r := range rep.Rows {
		if seen[r.ID] {
			c.add(SevError, ReportFile, "asset %s appears twice", r.ID)
		}
		seen[r.ID] = true
		counts[r.Grade]++
		switch r.Grade {
		case ir.GradeExact:
		case ir.GradeApproximate, ir.GradeManual, ir.GradeRetire:
			if len(r.Notes) == 0 {
				c.add(SevError, ReportFile, "asset %s is graded %s with no note (never translate silently)", r.ID, r.Grade)
			}
		default:
			c.add(SevError, ReportFile, "asset %s has unknown grade %q", r.ID, r.Grade)
		}
	}
	cv := rep.Coverage
	if cv.Total != len(rep.Rows) || cv.Exact != counts[ir.GradeExact] || cv.Approximate != counts[ir.GradeApproximate] ||
		cv.Manual != counts[ir.GradeManual] || cv.Retire != counts[ir.GradeRetire] {
		c.add(SevError, ReportFile, "coverage totals do not match the rows (edited by hand?)")
	}
	return rep, true
}

// rules reads every rule file, Prometheus and Loki, and returns alert names
// by monitor id.
func (c *checker) rules(rep report.Fidelity) map[string][]string {
	byMonitor := map[string][]string{}
	rows := map[string]report.Row{}
	for _, r := range rep.Rows {
		if r.Kind == string(ir.KindMonitor) {
			rows[r.OriginID] = r
		}
	}
	type ruleRef struct {
		alert  string
		labels map[string]string
	}
	for _, dir := range []string{RulesDir, LokiDir} {
		files, _ := filepath.Glob(filepath.Join(c.root, dir, "*.y*ml"))
		for _, f := range files {
			rel := filepath.ToSlash(mustRel(c.root, f))
			data, err := c.readPath(f)
			if err != nil {
				c.add(SevError, rel, "unreadable: %v", err)
				continue
			}
			var refs []ruleRef
			if dir == RulesDir {
				groups, errs := prometheus.ParseRuleFile(data)
				if len(errs) > 0 {
					c.add(SevError, rel, "invalid rule file: %v", errs[0])
					continue
				}
				for _, g := range groups.Groups {
					for _, r := range g.Rules {
						refs = append(refs, ruleRef{r.Alert, r.Labels})
					}
				}
			} else {
				// No LogQL parser here: check the rule file's shape only.
				var lf struct {
					Groups []struct {
						Name  string `yaml:"name"`
						Rules []struct {
							Alert  string            `yaml:"alert"`
							Expr   string            `yaml:"expr"`
							Labels map[string]string `yaml:"labels"`
						} `yaml:"rules"`
					} `yaml:"groups"`
				}
				if err := yaml.Unmarshal(data, &lf); err != nil {
					c.add(SevError, rel, "invalid rule file: %v", err)
					continue
				}
				for _, g := range lf.Groups {
					for _, r := range g.Rules {
						if r.Alert != "" && strings.TrimSpace(r.Expr) == "" {
							c.add(SevError, rel, "alert %s has no expression", r.Alert)
						}
						refs = append(refs, ruleRef{r.Alert, r.Labels})
					}
				}
			}
			for _, r := range refs {
				if r.alert == "" {
					continue
				}
				c.res.Rules++
				id := r.labels["opsmk_source_id"]
				if id == "" {
					c.add(SevWarning, rel, "alert %s has no opsmk_source_id label: it cannot be tied to a source asset", r.alert)
					continue
				}
				byMonitor[id] = append(byMonitor[id], r.alert)
				row, ok := rows[id]
				switch {
				case !ok:
					c.add(SevError, rel, "alert %s refers to monitor %s, which is not in the report", r.alert, id)
				case r.labels["opsmk_grade"] != string(row.Grade):
					c.add(SevError, rel, "alert %s is labelled grade %q but the report grades monitor %s %q", r.alert, r.labels["opsmk_grade"], id, row.Grade)
				}
			}
		}
	}
	for id, r := range rows {
		if (r.Grade == ir.GradeExact || r.Grade == ir.GradeApproximate) && len(byMonitor[id]) == 0 {
			c.add(SevError, RulesDir, "monitor %s (%s) is graded %s but has no rule", id, r.Title, r.Grade)
		}
	}
	return byMonitor
}

func (c *checker) dashboards(rep report.Fidelity) {
	for _, r := range rep.Rows {
		if r.Kind != string(ir.KindDashboard) || r.Grade == ir.GradeRetire {
			continue
		}
		for _, p := range strings.Split(r.Translation, ",") {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			c.listed(p, "dashboard", r.ID)
		}
	}
	for _, dir := range []string{PersesDir, GrafanaDir} {
		files, _ := filepath.Glob(filepath.Join(c.root, dir, "*.json"))
		for _, f := range files {
			rel := filepath.ToSlash(mustRel(c.root, f))
			data, err := c.readPath(f)
			if err != nil {
				c.add(SevError, rel, "unreadable: %v", err)
				continue
			}
			var d map[string]any
			if err := json.Unmarshal(data, &d); err != nil {
				c.add(SevError, rel, "does not parse: %v", err)
				continue
			}
			c.res.Dashboards++
			switch dir {
			case PersesDir:
				if d["kind"] != "Dashboard" {
					c.add(SevError, rel, "not a Perses Dashboard (kind %v)", d["kind"])
				}
			case GrafanaDir:
				if _, ok := d["panels"]; !ok || d["uid"] == nil {
					c.add(SevError, rel, "not a Grafana dashboard (no uid or panels)")
				}
			}
		}
	}
}

// slos checks that every OpenSLO file the report lists exists, and that
// each file in openslo/ is an OpenSLO v1 SLO whose queries parse as PromQL.
// (oslo validate is the full schema check; see make slo-check.)
func (c *checker) slos(rep report.Fidelity) {
	for _, r := range rep.Rows {
		if r.Kind != string(ir.KindSLO) || r.Grade == ir.GradeRetire {
			continue
		}
		for _, p := range strings.Split(r.Translation, ",") {
			if p = strings.TrimSpace(p); p == "" {
				continue
			}
			c.listed(p, "SLO", r.ID)
		}
	}
	files, _ := filepath.Glob(filepath.Join(c.root, OpenSLODir, "*.y*ml"))
	for _, f := range files {
		rel := filepath.ToSlash(mustRel(c.root, f))
		data, err := c.readPath(f)
		if err != nil {
			c.add(SevError, rel, "unreadable: %v", err)
			continue
		}
		type query struct {
			MetricSource struct {
				Type string            `yaml:"type"`
				Spec map[string]string `yaml:"spec"`
			} `yaml:"metricSource"`
		}
		var d struct {
			APIVersion string `yaml:"apiVersion"`
			Kind       string `yaml:"kind"`
			Spec       struct {
				Indicator struct {
					Spec struct {
						RatioMetric struct {
							Good  *query `yaml:"good"`
							Bad   *query `yaml:"bad"`
							Total *query `yaml:"total"`
						} `yaml:"ratioMetric"`
					} `yaml:"spec"`
				} `yaml:"indicator"`
			} `yaml:"spec"`
		}
		if err := yaml.Unmarshal(data, &d); err != nil {
			c.add(SevError, rel, "does not parse: %v", err)
			continue
		}
		c.res.SLOs++
		if d.APIVersion != "openslo/v1" || d.Kind != "SLO" {
			c.add(SevError, rel, "not an OpenSLO v1 SLO (apiVersion %q, kind %q)", d.APIVersion, d.Kind)
			continue
		}
		rm := d.Spec.Indicator.Spec.RatioMetric
		for _, part := range []struct {
			name string
			q    *query
		}{{"good", rm.Good}, {"bad", rm.Bad}, {"total", rm.Total}} {
			if part.q == nil || part.q.MetricSource.Type != "Prometheus" {
				continue
			}
			if _, err := prometheus.ParsePromQL(part.q.MetricSource.Spec["query"]); err != nil {
				c.add(SevError, rel, "the %s query does not parse as PromQL: %v", part.name, err)
			}
		}
		if rm.Total == nil || (rm.Good == nil) == (rm.Bad == nil) {
			c.add(SevError, rel, "the ratio metric needs a total and exactly one of good or bad")
		}
	}
}

type parityFile struct {
	SchemaVersion string `json:"schemaVersion"`
	Status        string `json:"status"`
	Checks        []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	} `json:"checks"`
	Alerts []struct {
		Alert  string `json:"alert"`
		Result struct {
			Status string `json:"status"`
		} `json:"result"`
	} `json:"alerts"`
	Panels []struct {
		Dashboard string `json:"dashboard"`
		Panel     string `json:"panel"`
		Result    struct {
			Status string `json:"status"`
		} `json:"result"`
	} `json:"panels"`
}

func (c *checker) parity(rep report.Fidelity, rules map[string][]string, p Policy) {
	dir := filepath.Join(c.root, ParityDir)
	var ingest, alerts, panels []string
	alertStatus := map[string]string{}
	tested := map[string]bool{}
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel := filepath.ToSlash(mustRel(c.root, path))
		data, rerr := c.readPath(path)
		if rerr != nil {
			c.add(SevError, rel, "unreadable: %v", rerr)
			return nil
		}
		switch {
		case strings.HasSuffix(path, ".test.yaml") || strings.HasSuffix(path, ".test.yml"):
			var tf struct {
				Tests []struct {
					AlertRuleTest []struct {
						Alertname string `yaml:"alertname"`
					} `yaml:"alert_rule_test"`
				} `yaml:"tests"`
			}
			if err := yaml.Unmarshal(data, &tf); err != nil {
				c.add(SevError, rel, "invalid promtool test file: %v", err)
				return nil
			}
			for _, t := range tf.Tests {
				for _, a := range t.AlertRuleTest {
					tested[a.Alertname] = true
				}
			}
		case strings.HasSuffix(path, ".json"):
			var pf parityFile
			if err := json.Unmarshal(data, &pf); err != nil {
				c.add(SevError, rel, "does not parse: %v", err)
				return nil
			}
			if pf.SchemaVersion != ParitySchema {
				c.add(SevWarning, rel, "not an opsmk parity result (schemaVersion %q); ignored", pf.SchemaVersion)
				return nil
			}
			c.res.ParityFiles++
			switch {
			case pf.Checks != nil:
				// Step 0 counts only when the file is consistent: the
				// summary and every check pass, and the four checks
				// are all there. A summary alone is not evidence.
				if msg := ingestProblem(pf); msg != "" {
					c.add(SevError, rel, "ingest parity (step 0) %s: asset parity does not count until it passes", msg)
					return nil
				}
				ingest = append(ingest, rel)
			case pf.Alerts != nil:
				alerts = append(alerts, rel)
				for _, a := range pf.Alerts {
					switch a.Result.Status {
					case "pass", "unproven":
					case "fail":
						c.add(SevError, rel, "alert %s failed parity", a.Alert)
					default:
						// Not evidence: the alert stays without a result.
						c.add(SevError, rel, "alert %s has no valid result status (%q)", a.Alert, a.Result.Status)
						continue
					}
					if prev, seen := alertStatus[a.Alert]; !seen || prev != "fail" {
						alertStatus[a.Alert] = a.Result.Status
					}
				}
			case pf.Panels != nil:
				panels = append(panels, rel)
				for _, pn := range pf.Panels {
					if pn.Result.Status == "fail" {
						c.add(SevError, rel, "panel %s / %s failed parity", pn.Dashboard, pn.Panel)
					}
				}
			}
		}
		return nil
	})
	if (len(alerts) > 0 || len(panels) > 0 || p.RequireParity) && len(ingest) == 0 {
		c.add(SevError, ParityDir, "no ingest parity result (opsmk parity ingest --json): asset parity only counts once step 0 passes")
	}
	if !p.RequireParity && len(alerts) == 0 {
		return
	}
	sev := SevWarning
	if p.RequireParity {
		sev = SevError
	}
	for _, r := range rep.Rows {
		if r.Kind != string(ir.KindMonitor) || (r.Grade != ir.GradeExact && r.Grade != ir.GradeApproximate) {
			continue
		}
		for _, alert := range rules[r.OriginID] {
			switch st, ok := alertStatus[alert]; {
			case !ok:
				c.add(sev, ParityDir, "alert %s has no parity result", alert)
			case st == "unproven" && !tested[alert]:
				c.add(sev, ParityDir, "alert %s is unproven and has no promtool test (opsmk parity alerts --tests)", alert)
			}
		}
	}
}

// ingestChecks are the checks an ingest parity result must hold.
var ingestChecks = []string{"canary", "exporter counters", "top-N series", "rejections"}

// ingestProblem says what keeps an ingest parity result from passing step
// 0, or "" when it passes.
func ingestProblem(pf parityFile) string {
	if pf.Status != "pass" {
		return fmt.Sprintf("is %q", pf.Status)
	}
	if len(pf.Checks) == 0 {
		return "has no checks"
	}
	have := map[string]bool{}
	for _, ch := range pf.Checks {
		if ch.Status != "pass" {
			return fmt.Sprintf("check %q is %q", ch.Name, ch.Status)
		}
		have[ch.Name] = true
	}
	for _, n := range ingestChecks {
		if !have[n] {
			return fmt.Sprintf("lacks the %q check", n)
		}
	}
	return ""
}

func (c *checker) policy(rep report.Fidelity, p Policy) {
	cv := rep.Coverage
	live := cv.Total - cv.Retire
	if p.MinAuto > 0 && live > 0 {
		share := float64(cv.Exact+cv.Approximate) / float64(live)
		if share < p.MinAuto {
			c.add(SevError, ReportFile, "%.0f%% of assets translate automatically; the policy needs %.0f%%", share*100, p.MinAuto*100)
		}
	}
	if p.MaxManual >= 0 && cv.Manual > p.MaxManual {
		c.add(SevError, ReportFile, "%d assets need manual work; the policy allows %d", cv.Manual, p.MaxManual)
	}
}

func mustRel(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return rel
}
