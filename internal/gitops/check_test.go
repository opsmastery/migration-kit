package gitops

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/translate"
)

// repo writes what opsmk translate writes for the dashboard and SLO
// corpora plus a slice of the monitor corpus.
func repo(t *testing.T) string {
	t.Helper()
	var snap ir.Snapshot
	for _, f := range []string{"snapshot.json", "dashboards-snapshot.json", "slos-snapshot.json"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "datadog", f))
		if err != nil {
			t.Fatal(err)
		}
		var s ir.Snapshot
		if err := json.Unmarshal(data, &s); err != nil {
			t.Fatal(err)
		}
		if snap.Vendor == "" {
			snap = s
			snap.Assets = s.Assets[:20]
			continue
		}
		for _, a := range s.Assets {
			if a.Kind == ir.KindDashboard || a.Kind == ir.KindSLO {
				snap.Assets = append(snap.Assets, a)
			}
		}
	}
	out, err := translate.Run(snap, translate.Options{GeneratedAt: time.Unix(0, 0), Dashboards: translate.DashboardsBoth})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(rel string, data []byte) {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(RulesDir, "datadog-monitors.rules.yaml"), out.RuleFile)
	for _, d := range out.Dashboards {
		write(d.PersesFile, d.Perses)
		write(d.GrafanaFile, d.Grafana)
	}
	for _, s := range out.SLOs {
		write(s.File, s.YAML)
	}
	rep, err := json.MarshalIndent(out.Report, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	write(ReportFile, rep)
	return dir
}

// noNetwork makes any HTTP or dial attempt fail the test.
func noNetwork(t *testing.T) {
	old := http.DefaultTransport
	http.DefaultTransport = &http.Transport{DialContext: func(_ context.Context, _, addr string) (net.Conn, error) {
		t.Errorf("check dialled %s", addr)
		return nil, os.ErrPermission
	}}
	t.Cleanup(func() { http.DefaultTransport = old })
}

func errorsOf(r Result) []string {
	var out []string
	for _, f := range r.Findings {
		if f.Severity == SevError {
			out = append(out, f.Path+": "+f.Message)
		}
	}
	return out
}

func TestCleanRepo(t *testing.T) {
	dir := repo(t)
	r, err := Check(dir, Policy{MaxManual: -1})
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK {
		t.Fatalf("clean repo fails: %v", errorsOf(r))
	}
	if r.Assets != 88 || r.Rules == 0 || r.Dashboards != 90 || r.SLOs != 23 {
		t.Errorf("counted %d assets, %d rules, %d dashboards, %d SLO files", r.Assets, r.Rules, r.Dashboards, r.SLOs)
	}
	// Policy limits.
	r, _ = Check(dir, Policy{MinAuto: 0.99, MaxManual: 0})
	if r.OK || len(errorsOf(r)) != 2 {
		t.Errorf("policy: %v", errorsOf(r))
	}
}

func TestDrift(t *testing.T) {
	dir := repo(t)
	rules := filepath.Join(dir, RulesDir, "datadog-monitors.rules.yaml")
	data, _ := os.ReadFile(rules)
	// A hand edit that changes one grade label.
	s := strings.Replace(string(data), "opsmk_grade: approximate", "opsmk_grade: exact", 1)
	if err := os.WriteFile(rules, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
	// A dashboard file deleted.
	pf, _ := filepath.Glob(filepath.Join(dir, PersesDir, "*.json"))
	if err := os.Remove(pf[0]); err != nil {
		t.Fatal(err)
	}
	r, _ := Check(dir, Policy{MaxManual: -1})
	errs := strings.Join(errorsOf(r), "\n")
	for _, want := range []string{`labelled grade "exact"`, "missing: the report lists it"} {
		if !strings.Contains(errs, want) {
			t.Errorf("no %q in:\n%s", want, errs)
		}
	}
}

func TestParityEvidence(t *testing.T) {
	noNetwork(t)
	dir := repo(t)
	write := func(name string, v any) {
		data, _ := json.Marshal(v)
		if err := os.MkdirAll(filepath.Join(dir, ParityDir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ParityDir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Alert results with no ingest result: error.
	write("alerts.json", map[string]any{"schemaVersion": ParitySchema, "status": "fail", "alerts": []any{
		map[string]any{"alert": "x", "result": map[string]any{"status": "fail"}},
	}})
	r, _ := Check(dir, Policy{MaxManual: -1})
	errs := strings.Join(errorsOf(r), "\n")
	if !strings.Contains(errs, "no ingest parity result") || !strings.Contains(errs, "alert x failed parity") {
		t.Errorf("errors:\n%s", errs)
	}
	// Ingest passes, no alert failures, but require-parity: every rule needs evidence.
	write("ingest.json", ingestResult("pass", "pass", "pass", "pass", "pass"))
	write("alerts.json", map[string]any{"schemaVersion": ParitySchema, "status": "pass", "alerts": []any{}})
	r, _ = Check(dir, Policy{MaxManual: -1})
	if !r.OK {
		t.Errorf("without require-parity, missing evidence is a warning: %v", errorsOf(r))
	}
	r, _ = Check(dir, Policy{MaxManual: -1, RequireParity: true})
	if r.OK || !strings.Contains(strings.Join(errorsOf(r), "\n"), "has no parity result") {
		t.Errorf("require-parity: %v", errorsOf(r))
	}
}

func TestMissingReport(t *testing.T) {
	r, err := Check(t.TempDir(), Policy{})
	if err != nil || r.OK {
		t.Errorf("empty dir: ok=%v err=%v", r.OK, err)
	}
	if _, err := Check(filepath.Join(t.TempDir(), "nope"), Policy{}); err == nil {
		t.Error("missing dir: no error")
	}
}

// ingestResult is an ingest parity file with a summary status and the four
// checks' statuses ("" leaves a check out).
func ingestResult(status string, checks ...string) map[string]any {
	var cs []any
	for i, st := range checks {
		if st != "" {
			cs = append(cs, map[string]any{"name": ingestChecks[i], "status": st})
		}
	}
	return map[string]any{"schemaVersion": ParitySchema, "status": status, "checks": cs}
}

// A passing summary is not enough: every check must pass, and all four
// must be there.
func TestIngestEvidenceMustBeConsistent(t *testing.T) {
	noNetwork(t)
	for name, tc := range map[string]struct {
		file map[string]any
		want string
	}{
		"no checks":      {map[string]any{"schemaVersion": ParitySchema, "status": "pass", "checks": []any{}}, "has no checks"},
		"failed check":   {ingestResult("pass", "pass", "fail", "pass", "pass"), `check "exporter counters" is "fail"`},
		"unproven check": {ingestResult("pass", "unproven", "pass", "pass", "pass"), `check "canary" is "unproven"`},
		"missing check":  {ingestResult("pass", "pass", "pass", "pass", ""), `lacks the "rejections" check`},
		"summary not ok": {ingestResult("unproven", "pass", "pass", "pass", "pass"), `is "unproven"`},
	} {
		t.Run(name, func(t *testing.T) {
			dir := repo(t)
			data, _ := json.Marshal(tc.file)
			if err := os.MkdirAll(filepath.Join(dir, ParityDir), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ParityDir, "ingest.json"), data, 0o644); err != nil {
				t.Fatal(err)
			}
			r, _ := Check(dir, Policy{MaxManual: -1})
			errs := strings.Join(errorsOf(r), "\n")
			if r.OK || !strings.Contains(errs, tc.want) {
				t.Errorf("want %q in:\n%s", tc.want, errs)
			}
		})
	}
}

// An alert entry without a valid status is not evidence for that alert.
func TestAlertEvidenceNeedsStatus(t *testing.T) {
	noNetwork(t)
	dir := repo(t)
	alert := firstAlert(t, dir)
	write := func(name string, v any) {
		data, _ := json.Marshal(v)
		if err := os.MkdirAll(filepath.Join(dir, ParityDir), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ParityDir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("ingest.json", ingestResult("pass", "pass", "pass", "pass", "pass"))
	write("alerts.json", map[string]any{"schemaVersion": ParitySchema, "status": "pass", "alerts": []any{
		map[string]any{"alert": alert, "result": map[string]any{}},
	}})
	r, _ := Check(dir, Policy{MaxManual: -1, RequireParity: true})
	errs := strings.Join(errorsOf(r), "\n")
	for _, want := range []string{"alert " + alert + " has no valid result status", "alert " + alert + " has no parity result"} {
		if !strings.Contains(errs, want) {
			t.Errorf("want %q in:\n%s", want, errs)
		}
	}
}

// firstAlert is an alert the repo's rules hold for a monitor that needs
// parity evidence: the first one require-parity reports as missing.
func firstAlert(t *testing.T, dir string) string {
	t.Helper()
	r, _ := Check(dir, Policy{MaxManual: -1, RequireParity: true})
	for _, e := range errorsOf(r) {
		if i := strings.Index(e, "alert "); i >= 0 && strings.HasSuffix(e, " has no parity result") {
			return strings.TrimSuffix(e[i+len("alert "):], " has no parity result")
		}
	}
	t.Fatalf("no alert needs evidence: %v", errorsOf(r))
	return ""
}

// OpenSLO files must exist when the report lists them, be OpenSLO v1 SLOs,
// and carry queries that parse as PromQL.
func TestSLOFiles(t *testing.T) {
	dir := repo(t)
	files, _ := filepath.Glob(filepath.Join(dir, OpenSLODir, "*.yaml"))
	if len(files) < 3 {
		t.Fatalf("%d SLO files", len(files))
	}
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	broken := strings.Replace(string(data), "query: sum(rate(", "query: sum((rate(", 1)
	if err := os.WriteFile(files[0], []byte(broken), 0o644); err != nil {
		t.Fatal(err)
	}
	data, _ = os.ReadFile(files[1])
	if err := os.WriteFile(files[1], []byte(strings.Replace(string(data), "kind: SLO", "kind: SLI", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(files[2]); err != nil {
		t.Fatal(err)
	}
	r, err := Check(dir, Policy{MaxManual: -1})
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(errorsOf(r), "\n")
	for _, want := range []string{"does not parse as PromQL", "not an OpenSLO v1 SLO", "missing: the report lists it for SLO"} {
		if !strings.Contains(got, want) {
			t.Errorf("no finding %q in:\n%s", want, got)
		}
	}
}

// The report can come from an untrusted pull request: a listed path that
// leaves the repository is an error and is never opened.
func TestListedPathOutsideRepo(t *testing.T) {
	dir := repo(t)
	p := filepath.Join(dir, filepath.FromSlash(ReportFile))
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`"translation": "perses/[^"]*"`)
	if !re.Match(data) {
		t.Fatal("no Perses translation in the report")
	}
	if err := os.WriteFile(p, re.ReplaceAll(data, []byte(`"translation": "../../outside.json"`)), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Check(dir, Policy{MaxManual: -1})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(errorsOf(r), "\n"); !strings.Contains(got, "outside the repository") {
		t.Errorf("no outside-path finding in:\n%s", got)
	}
}

// A listed file that is a symlink out of the repository is not followed.
func TestListedSymlinkOutsideRepo(t *testing.T) {
	dir := repo(t)
	files, _ := filepath.Glob(filepath.Join(dir, PersesDir, "*.json"))
	if len(files) == 0 {
		t.Fatal("no Perses files")
	}
	secret := filepath.Join(t.TempDir(), "secret.json")
	if err := os.WriteFile(secret, []byte(`{"kind":"Dashboard"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(files[0]); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, files[0]); err != nil {
		t.Fatal(err)
	}
	r, err := Check(dir, Policy{MaxManual: -1})
	if err != nil {
		t.Fatal(err)
	}
	rel := filepath.ToSlash(mustRel(dir, files[0]))
	found := false
	for _, f := range r.Findings {
		found = found || (f.Path == rel && f.Severity == SevError)
	}
	if !found {
		t.Errorf("no error for the symlinked %s in:\n%s", rel, strings.Join(errorsOf(r), "\n"))
	}
}

// Log monitors have their rules in the Loki rule file; the check ties them to
// the report like Prometheus rules.
func TestLokiRules(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "datadog", "snapshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	var snap ir.Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	snap.Assets = snap.Assets[35:50] // holds log monitor 100039 and trace monitor 100047
	out, err := translate.Run(snap, translate.Options{GeneratedAt: time.Unix(0, 0)})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.LokiRuleFile) == 0 {
		t.Fatal("no Loki rule file for a slice with a log monitor")
	}
	dir := t.TempDir()
	lokiFile := filepath.Join(dir, LokiDir, "datadog-log-monitors.rules.yaml")
	rep, _ := json.Marshal(out.Report)
	for rel, b := range map[string][]byte{
		filepath.Join(RulesDir, "datadog-monitors.rules.yaml"):    out.RuleFile,
		filepath.Join(LokiDir, "datadog-log-monitors.rules.yaml"): out.LokiRuleFile,
		ReportFile: rep,
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, rel), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r, err := Check(dir, Policy{MaxManual: -1})
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK {
		t.Fatalf("clean repo fails: %v", errorsOf(r))
	}

	// A hand edit of a grade label in the Loki file is drift.
	s := strings.Replace(string(out.LokiRuleFile), "opsmk_grade: approximate", "opsmk_grade: exact", 1)
	if err := os.WriteFile(lokiFile, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
	r, _ = Check(dir, Policy{MaxManual: -1})
	if errs := strings.Join(errorsOf(r), "\n"); !strings.Contains(errs, `labelled grade "exact"`) {
		t.Errorf("edited grade label not found:\n%s", errs)
	}

	// Without the Loki file the log monitor has no rule.
	if err := os.Remove(lokiFile); err != nil {
		t.Fatal(err)
	}
	r, _ = Check(dir, Policy{MaxManual: -1})
	if errs := strings.Join(errorsOf(r), "\n"); !strings.Contains(errs, "monitor 100039") || !strings.Contains(errs, "has no rule") {
		t.Errorf("missing Loki rule not found:\n%s", errs)
	}
}
