package conformance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/source/datadog"
	"github.com/opsmastery/migration-kit/internal/target/perses"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

// What Perses puts in place of a variable in a Loki query. No Perses is
// linked into the build, so these tests follow its sources at the versions
// scripts/lint-dashboards.sh pins, read on 2026-12-28:
//
//   - perses/plugins, loki/v0.7.1, get-loki-time-series-data.ts and
//     get-loki-log-data.ts: both run replaceVariables over the query with
//     the dashboard's variable state, and nothing else.
//   - perses/shared, v0.55.1, components/src/utils/variable-interpolation.ts:
//     $name, ${name} and ${name:format}. A list of values with no format is
//     written (a|b), a single text as it is, and neither is escaped. The
//     regex format puts a backslash before each of - / \ ^ $ * + ? . ( ) |
//     [ ] { } and writes (a|b).
//   - perses/shared, v0.55.1, dashboards/src/context/VariableProvider/
//     VariableProvider.tsx: when All is selected and the variable has a
//     customAllValue, the value becomes that text, and a format written in
//     the query is applied to it like to any other value. So ${name:regex}
//     turns the all value .* into (\.\*), which matches the two characters
//     ".*" and nothing else.
//
// That last point is why a Perses query holds ${name} and not Grafana's
// ${name:regex}: with the format, All shows nothing.

var persesVariable = regexp.MustCompile(`\$\{(\w+)(?::([^}]+))?\}|\$(\w+)`)

var persesRegexSpecial = regexp.MustCompile(`[-/\\^$*+?.()|\[\]{}]`)

// persesFill is replaceVariables for one selection applied to every user
// variable of the query: nil is All with the custom all value ".*", anything
// else the selected values of a variable that allows several.
func persesFill(expr string, vals []string) string {
	return persesVariable.ReplaceAllStringFunc(expr, func(ref string) string {
		m := persesVariable.FindStringSubmatch(ref)
		name, format := m[1], m[2]
		if name == "" {
			name = m[3]
		}
		if strings.HasPrefix(name, "__") {
			return ref // a built-in, such as __range_ms
		}
		list := vals
		if vals == nil {
			list = []string{".*"}
		}
		switch format {
		case "regex":
			out := make([]string, len(list))
			for i, v := range list {
				out[i] = persesRegexSpecial.ReplaceAllString(v, `\$0`)
			}
			return "(" + strings.Join(out, "|") + ")"
		case "":
			if vals == nil {
				return ".*" // a text value with no format: raw
			}
			return "(" + strings.Join(list, "|") + ")"
		}
		return ref
	})
}

// persesVariableTarget is one Loki target of the Perses path that holds a
// user variable, with the panel's notes and the rendered dashboard.
type persesVariableTarget struct {
	file   string
	expr   string
	notes  []ir.Note
	names  []string
	render []byte
}

func persesVariableTargets(t *testing.T) []persesVariableTarget {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("datadog-dashboard-events", "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no cases: %v", err)
	}
	var out []persesVariableTarget
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var c dashEventCase
		if err := yaml.Unmarshal(data, &c); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		raw, err := json.Marshal(map[string]any{"id": "case", "title": c.Name, "layout_type": "ordered",
			"widgets":            []any{map[string]any{"definition": c.Source.Widget}},
			"template_variables": c.Source.TemplateVariables})
		if err != nil {
			t.Fatal(err)
		}
		var d datadog.Dashboard
		if err := json.Unmarshal(raw, &d); err != nil {
			t.Fatal(err)
		}
		a, err := datadog.DashboardAsset(d)
		if err != nil {
			t.Fatal(err)
		}
		tr, err := prometheus.TranslateDashboard(*a, prometheus.Options{Events: perses.TranslateEvents})
		if err != nil {
			t.Fatal(err)
		}
		p, err := perses.Render(tr, perses.Options{})
		if err != nil {
			t.Fatal(err)
		}
		r := tr.Panels[0].Result
		for _, tg := range r.Targets {
			var names []string
			for _, m := range persesVariable.FindAllStringSubmatch(tg.Expr, -1) {
				n := m[1]
				if n == "" {
					n = m[3]
				}
				if !strings.HasPrefix(n, "__") {
					names = append(names, n)
				}
			}
			if len(names) > 0 {
				out = append(out, persesVariableTarget{file: file, expr: tg.Expr, notes: r.Notes, names: names, render: p.JSON})
			}
		}
	}
	return out
}

// Every Perses Loki target that holds a template variable stays a query
// Loki can read and matches what was selected: All, one value, several.
func TestPersesVariableFill(t *testing.T) {
	targets := persesVariableTargets(t)
	if len(targets) < 6 {
		t.Fatalf("%d Perses targets with a template variable, want at least 6", len(targets))
	}
	plain := [][]string{nil, {"web"}, {"web", "api"}, {"web-01", "web_02"}}
	for _, tg := range targets {
		t.Run(strings.TrimSuffix(filepath.Base(tg.file), ".yaml"), func(t *testing.T) {
			var pd struct {
				Spec struct {
					Variables []struct {
						Spec struct {
							Name           string `json:"name"`
							AllowAllValue  bool   `json:"allowAllValue"`
							AllowMultiple  bool   `json:"allowMultiple"`
							CustomAllValue string `json:"customAllValue"`
						} `json:"spec"`
					} `json:"variables"`
				} `json:"spec"`
			}
			if err := json.Unmarshal(tg.render, &pd); err != nil {
				t.Fatal(err)
			}
			for _, n := range tg.names {
				found := false
				for _, v := range pd.Spec.Variables {
					if v.Spec.Name == n {
						found = true
						if !v.Spec.AllowAllValue || !v.Spec.AllowMultiple || v.Spec.CustomAllValue != ".*" {
							t.Errorf("variable %s: %+v; the fill below assumes All, several values and the all value .*", n, v.Spec)
						}
					}
				}
				if !found {
					t.Errorf("%s names the variable %s, and the dashboard does not define it", tg.expr, n)
				}
			}
			written, clean := stringTokens(tg.expr)
			if !clean {
				t.Fatalf("%s does not scan", tg.expr)
			}
			for _, vals := range plain {
				filled := persesFill(tg.expr, vals)
				lits, clean := stringTokens(filled)
				if !clean || len(lits) != len(written) {
					t.Errorf("%q: %s does not scan into the same %d strings: %q", vals, filled, len(written), lits)
					continue
				}
				for i, lit := range lits {
					pattern, err := unquoteFor("loki", lit)
					if err != nil {
						t.Errorf("%q: Loki refuses the string %s in %s: %v", vals, lit, filled, err)
						continue
					}
					if !persesVariable.MatchString(written[i]) || strings.Contains(written[i], "__range") {
						continue
					}
					re, err := regexp.Compile("^(?s:" + pattern + ")$")
					if err != nil {
						t.Errorf("%q: %s is not a regex: %v", vals, pattern, err)
						continue
					}
					for _, v := range vals {
						if !re.MatchString(v) {
							t.Errorf("%q: %s does not match the selected value %q", vals, pattern, v)
						}
						whole := strings.Trim(written[i], "`")
						if (whole == "${"+tg.names[0]+"}" || whole == "${"+tg.names[0]+":regex}") && re.MatchString(v+"x") {
							t.Errorf("%q: %s matches %q", vals, pattern, v+"x")
						}
					}
					if vals == nil && (!re.MatchString("") || !re.MatchString("any value")) {
						t.Errorf("All: %s in %s does not match every value", pattern, filled)
					}
				}
			}
		})
	}
}

// One case written out by hand: the Perses query of log-template-variable
// and what Perses makes of it for All, one value, several values, and
// values with regex characters.
func TestPersesVariableFillWrittenOut(t *testing.T) {
	const want = "sum(count_over_time({service_name=~\".+\", deployment_environment=~`${env}`} | detected_level=\"error\" [1m]))"
	var got string
	for _, tg := range persesVariableTargets(t) {
		if filepath.Base(tg.file) == "log-template-variable.yaml" {
			got = tg.expr
		}
	}
	if got != want {
		t.Fatalf("Perses target of log-template-variable:\n got %s\nwant %s", got, want)
	}
	for _, c := range []struct {
		name   string
		vals   []string
		filled string
		match  []string
		miss   []string
		broken bool
	}{
		{name: "All", vals: nil, filled: "`.*`", match: []string{"prod", "", "any value"}},
		{name: "one value", vals: []string{"prod"}, filled: "`(prod)`", match: []string{"prod"}, miss: []string{"production", "", "dev"}},
		{name: "several values", vals: []string{"prod", "staging"}, filled: "`(prod|staging)`", match: []string{"prod", "staging"}, miss: []string{"dev", "prodstaging"}},
		// Perses does not escape: the value still matches itself, and the
		// dot also matches any other character. The note says so.
		{name: "a dot", vals: []string{"eu.prod"}, filled: "`(eu.prod)`", match: []string{"eu.prod", "euxprod"}, miss: []string{"eu.production"}},
		// A plus sign changes the meaning: the value no longer matches itself.
		{name: "a plus", vals: []string{"a+b"}, filled: "`(a+b)`", match: []string{"ab", "aab"}, miss: []string{"a+b"}},
		// An open parenthesis leaves a regex Loki refuses.
		{name: "a parenthesis", vals: []string{"c(d"}, filled: "`(c(d)`", broken: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			filled := persesFill(got, c.vals)
			wantFilled := strings.Replace(want, "`${env}`", c.filled, 1)
			if filled != wantFilled {
				t.Fatalf("filled in as\n     %s\nwant %s", filled, wantFilled)
			}
			pattern, err := unquoteFor("loki", c.filled)
			if err != nil {
				t.Fatalf("Loki refuses the string %s: %v", c.filled, err)
			}
			re, err := regexp.Compile("^(?s:" + pattern + ")$")
			if c.broken {
				if err == nil {
					t.Errorf("%s compiles; the limit in the note no longer holds", pattern)
				}
				return
			}
			if err != nil {
				t.Fatalf("%s is not a regex: %v", pattern, err)
			}
			for _, v := range c.match {
				if !re.MatchString(v) {
					t.Errorf("%s does not match %q", pattern, v)
				}
			}
			for _, v := range c.miss {
				if re.MatchString(v) {
					t.Errorf("%s matches %q", pattern, v)
				}
			}
		})
	}
}

// Why Grafana's form is not written for Perses: Perses applies the regex
// format to the all value too.
func TestPersesRegexFormatBreaksAll(t *testing.T) {
	filled := persesFill("{env=~`${env:regex}`}", nil)
	if filled != "{env=~`(\\.\\*)`}" {
		t.Fatalf("filled in as %s", filled)
	}
	re := regexp.MustCompile(`^(?s:(\.\*))$`)
	if re.MatchString("prod") || !re.MatchString(".*") {
		t.Error("the regex-formatted all value should match the text .* only")
	}
}

// A Perses note never names Grafana or its format, and says what Perses
// does not do: escape the values.
func TestPersesVariableNotes(t *testing.T) {
	for _, tg := range persesVariableTargets(t) {
		found := false
		for _, n := range tg.notes {
			// The reader's EVENT_QUERY note names both writers. Any other
			// note on a Perses panel speaks of Perses only.
			if strings.Contains(n.Message, "other formats keep the panel as text") {
				t.Errorf("%s: %s says a Perses log panel stays text: %s", tg.file, n.Code, n.Message)
			}
			if n.Code != "EVENT_QUERY" && (strings.Contains(n.Message, "Grafana") || strings.Contains(n.Message, ":regex}") || strings.Contains(n.Message, "$__")) {
				t.Errorf("%s: Perses note %s speaks of Grafana: %s", tg.file, n.Code, n.Message)
			}
			if n.Code == prometheus.NoteTemplateVariable {
				found = true
				for _, words := range []string{"Perses fills in", "does not escape", "${" + tg.names[0] + "}"} {
					if !strings.Contains(n.Message, words) {
						t.Errorf("%s: %s note lacks %q: %s", tg.file, n.Code, words, n.Message)
					}
				}
			}
		}
		if !found {
			t.Errorf("%s: no %s note on a Perses target with a variable", tg.file, prometheus.NoteTemplateVariable)
		}
	}
}
