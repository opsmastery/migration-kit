package conformance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"text/scanner"

	"github.com/prometheus/prometheus/util/strutil"
	"gopkg.in/yaml.v3"

	"github.com/opsmastery/migration-kit/internal/source/datadog"
	"github.com/opsmastery/migration-kit/internal/target/grafana"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

// What Grafana puts in place of ${name:regex} in a Loki or Tempo target, and
// whether Loki and Tempo can read the result. No Grafana, Loki or Tempo is
// linked into the build, so these tests follow their sources, read on
// 2026-12-28:
//
//   - grafana/grafana, packages/grafana-data/src/text/string.ts, escapeRegex:
//     one backslash before each of \ ^ $ * + ? . ( ) | [ ] { } /
//   - grafana/scenes, packages/scenes/src/variables/interpolation/formatRegistry.ts,
//     the regex format: one value is written escaped, several as (a|b).
//     sceneInterpolator.ts: a format written in the query wins over the one
//     the data source asks for.
//   - grafana/scenes, packages/scenes/src/variables/variants/MultiValueVariable.ts,
//     CustomAllValue: the variable's all value (.* here) is written as it is.
//   - grafana/loki, pkg/logql/syntax/lex.go: a String or RawString token of
//     Go's text/scanner is read with Prometheus's strutil.Unquote.
//   - grafana/tempo, pkg/traceql/lexer.go: the same tokens, read with
//     strconv.Unquote.
//
// Both unquote functions refuse \. in a double-quoted string and take a
// backtick string as it is, which is why a variable is written in backticks.

var grafanaRegexSpecial = regexp.MustCompile(`[\\^$*+?.()|\[\]{}/]`)

// grafanaRegex is the text Grafana writes for ${name:regex}: nil is All.
func grafanaRegex(vals []string) string {
	if vals == nil {
		return ".*"
	}
	out := make([]string, len(vals))
	for i, v := range vals {
		out[i] = grafanaRegexSpecial.ReplaceAllString(v, `\$0`)
	}
	if len(out) == 1 {
		return out[0]
	}
	return "(" + strings.Join(out, "|") + ")"
}

var regexVariable = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*):regex\}`)

// stringTokens returns the string literals of a query, found the way the
// Loki and Tempo lexers find them, and whether the scanner read it cleanly.
func stringTokens(expr string) ([]string, bool) {
	var s scanner.Scanner
	s.Init(strings.NewReader(expr))
	clean := true
	s.Error = func(*scanner.Scanner, string) { clean = false }
	var out []string
	for tok := s.Scan(); tok != scanner.EOF; tok = s.Scan() {
		if tok == scanner.String || tok == scanner.RawString {
			out = append(out, s.TokenText())
		}
	}
	return out, clean
}

// unquoteFor reads a string literal as the target's lexer does.
func unquoteFor(datasource, lit string) (string, error) {
	if datasource == "tempo" {
		return strconv.Unquote(lit)
	}
	return strutil.Unquote(lit)
}

// fillValues are selections of a multi-value variable. The long value holds
// every character Grafana's regex format escapes.
var fillValues = [][]string{
	nil, // All
	{"web"},
	{"web", "api"},
	{"checkout.api"},
	{"web-01.example.com", "web-02.example.com"},
	{`a\b^c$d*e+f?g.h(i)j|k[l]m{n}o/p`},
	{`say "hi"`, `it's`},
}

// Every target that holds a template variable stays a query Loki and Tempo
// can read, whatever is selected, and matches what was selected.
func TestGrafanaVariableFill(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("datadog-dashboard-events", "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no cases: %v", err)
	}
	checked := 0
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
		tr, err := prometheus.TranslateDashboard(*a, prometheus.Options{Events: grafana.TranslateEvents})
		if err != nil {
			t.Fatal(err)
		}
		g, err := grafana.Render(tr)
		if err != nil {
			t.Fatal(err)
		}
		var gd struct {
			Templating struct {
				List []struct {
					Name       string `json:"name"`
					IncludeAll bool   `json:"includeAll"`
					AllValue   string `json:"allValue"`
					Multi      bool   `json:"multi"`
				} `json:"list"`
			} `json:"templating"`
		}
		if err := json.Unmarshal(g.JSON, &gd); err != nil {
			t.Fatal(err)
		}
		for _, tg := range tr.Panels[0].Result.Targets {
			names := regexVariable.FindAllStringSubmatch(tg.Expr, -1)
			if len(names) == 0 {
				if strings.Contains(tg.Expr, "${") && !strings.Contains(tg.Expr, "$__") {
					t.Errorf("%s: %s holds a variable that is not ${name:regex}", file, tg.Expr)
				}
				continue
			}
			checked++
			t.Run(strings.TrimSuffix(filepath.Base(file), ".yaml"), func(t *testing.T) {
				// The dashboard defines each variable under the same name,
				// letter case included, with .* for All.
				for _, n := range names {
					found := false
					for _, v := range gd.Templating.List {
						if v.Name == n[1] {
							found = true
							if !v.IncludeAll || !v.Multi || v.AllValue != ".*" {
								t.Errorf("variable %s: includeAll %v, multi %v, allValue %q", v.Name, v.IncludeAll, v.Multi, v.AllValue)
							}
						}
					}
					if !found {
						t.Errorf("%s names ${%s:regex}, and the dashboard has no variable of that name: %+v", tg.Expr, n[1], gd.Templating.List)
					}
				}
				written, clean := stringTokens(tg.Expr)
				if !clean {
					t.Fatalf("%s does not scan", tg.Expr)
				}
				for _, vals := range fillValues {
					filled := regexVariable.ReplaceAllStringFunc(tg.Expr, func(string) string { return grafanaRegex(vals) })
					lits, clean := stringTokens(filled)
					if !clean || len(lits) != len(written) {
						t.Errorf("%q: %s does not scan into the same %d strings: %q", vals, filled, len(written), lits)
						continue
					}
					for i, lit := range lits {
						pattern, err := unquoteFor(tg.Datasource, lit)
						if err != nil {
							t.Errorf("%q: %s refuses the string %s in %s: %v", vals, tg.Datasource, lit, filled, err)
							continue
						}
						if !regexVariable.MatchString(written[i]) {
							continue
						}
						// Loki and Tempo anchor a regex match at both ends.
						re, err := regexp.Compile("^(?s:" + pattern + ")$")
						if err != nil {
							t.Errorf("%q: %s is not a regex: %v", vals, pattern, err)
							continue
						}
						for _, v := range vals {
							if !re.MatchString(v) {
								t.Errorf("%q: %s does not match the selected value %q", vals, pattern, v)
							}
							// Only when the variable is the whole pattern is
							// a near miss sure to be outside it.
							if strings.Trim(written[i], "`") != "${"+names[0][1]+":regex}" {
								continue
							}
							if re.MatchString(v + "x") {
								t.Errorf("%q: %s matches %q", vals, pattern, v+"x")
							}
							if miss := strings.ReplaceAll(v, ".", "x"); miss != v && re.MatchString(miss) {
								t.Errorf("%q: %s matches %q, so a dot was left a wildcard", vals, pattern, miss)
							}
						}
						if vals == nil && (!re.MatchString("") || !re.MatchString("any value")) {
							t.Errorf("All: %s does not match every value", pattern)
						}
					}
				}
			})
		}
	}
	if checked < 6 {
		t.Errorf("%d targets with a template variable were checked, want at least 6", checked)
	}
}

// Why a variable is not written between double quotes: Grafana's regex
// format escapes a dot with one backslash, and neither Loki nor Tempo takes
// \. in a double-quoted string. A backtick string takes it as it is.
func TestRegexFormatNeedsBacktickString(t *testing.T) {
	filled := grafanaRegex([]string{"checkout.api"})
	if filled != `checkout\.api` {
		t.Fatalf("filled in as %s", filled)
	}
	for _, ds := range []string{"loki", "tempo"} {
		if _, err := unquoteFor(ds, `"`+filled+`"`); err == nil {
			t.Errorf("%s reads %q, so double quotes would do", ds, filled)
		}
		got, err := unquoteFor(ds, "`"+filled+"`")
		if err != nil || got != filled {
			t.Errorf("%s reads the backtick string as %q, %v", ds, got, err)
		}
	}
}

// The known limit of the backtick string: a selected value that holds a
// backtick ends the string early. The TEMPLATE_VARIABLE note says so.
func TestBacktickInSelectedValueBreaksTheQuery(t *testing.T) {
	filled := "{service_name=~`" + grafanaRegex([]string{"a`b"}) + "`}"
	lits, clean := stringTokens(filled)
	if clean && len(lits) == 1 {
		t.Errorf("%s scans as one string %q; the limit in the note no longer holds", filled, lits)
	}
}
