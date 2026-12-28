package conformance

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/source/datadog"
	"github.com/opsmastery/migration-kit/internal/target/events"
	"github.com/opsmastery/migration-kit/internal/target/grafana"
	"github.com/opsmastery/migration-kit/internal/target/perses"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

// dashEventCase is one dashboard widget that reads logs or spans
// (datadog-dashboard-events/): the widget definition, and the Grafana
// panel's Loki or Tempo targets, grade and notes. Like the monitor cases,
// none is exact: there is no LogQL or TraceQL engine in the build.
type dashEventCase struct {
	Name   string `yaml:"name"`
	Source struct {
		// Widget is the widget definition as the Datadog API returns it.
		Widget map[string]any `yaml:"widget"`
		// TemplateVariables are the dashboard's template variables, as
		// the Datadog API returns them.
		TemplateVariables []map[string]any `yaml:"template_variables"`
	} `yaml:"source"`
	Expected struct {
		Grade   ir.Grade `yaml:"grade"`
		Unit    string   `yaml:"unit"`
		Targets []struct {
			Datasource string `yaml:"datasource"`
			Expr       string `yaml:"expr"`
			Instant    bool   `yaml:"instant"`
		} `yaml:"targets"`
		Notes []string `yaml:"notes"`
		// Query, when set, is the first query as the snapshot stores it: a
		// search that stays manual keeps the text of the source.
		Query string `yaml:"query"`
		// NoteText maps a note code to words its message must hold.
		NoteText map[string]string `yaml:"note_text"`
	} `yaml:"expected"`
}

func TestDatadogDashboardEvents(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("datadog-dashboard-events", "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no cases: %v", err)
	}
	names := map[string]string{}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var c dashEventCase
		dec := yaml.NewDecoder(strings.NewReader(string(data)))
		dec.KnownFields(true)
		if err := dec.Decode(&c); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if c.Name == "" || c.Source.Widget == nil || !c.Expected.Grade.Valid() {
			t.Fatalf("%s: name, source.widget and a valid expected.grade are required", file)
		}
		if c.Expected.Grade == ir.GradeExact {
			t.Fatalf("%s: exact needs fixture evaluation, which these cases do not have", file)
		}
		if (c.Expected.Grade == ir.GradeManual) != (len(c.Expected.Targets) == 0) {
			t.Fatalf("%s: a manual case has no targets, and only a manual case", file)
		}
		if other, dup := names[c.Name]; dup {
			t.Fatalf("%s: name %q already used by %s", file, c.Name, other)
		}
		names[c.Name] = file
		t.Run(strings.TrimSuffix(filepath.Base(file), ".yaml"), func(t *testing.T) {
			checkDashEventCase(t, c)
		})
	}
}

func checkDashEventCase(t *testing.T, c dashEventCase) {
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
	if len(tr.Panels) != 1 {
		t.Fatalf("%d panels, want 1", len(tr.Panels))
	}
	r := tr.Panels[0].Result
	if r.Grade != c.Expected.Grade {
		t.Errorf("grade = %s, want %s (notes %v)", r.Grade, c.Expected.Grade, r.Notes)
	}
	var got []string
	for _, tg := range r.Targets {
		got = append(got, tg.Datasource+" instant="+boolText(tg.Instant)+" "+tg.Expr)
	}
	var want []string
	for _, tg := range c.Expected.Targets {
		want = append(want, tg.Datasource+" instant="+boolText(tg.Instant)+" "+tg.Expr)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("targets:\n got  %q\n want %q", got, want)
	}
	var codes []string
	seen := map[string]bool{}
	for _, n := range r.Notes {
		if !seen[n.Code] {
			seen[n.Code] = true
			codes = append(codes, n.Code)
		}
	}
	if !reflect.DeepEqual(codes, c.Expected.Notes) {
		t.Errorf("notes = %v, want %v", codes, c.Expected.Notes)
	}
	if c.Expected.Query != "" {
		if len(a.Panels[0].Queries) == 0 || a.Panels[0].Queries[0].Query.Text != c.Expected.Query {
			t.Errorf("stored query:\n got  %+v\n want %s", a.Panels[0].Queries, c.Expected.Query)
		}
	}
	for code, words := range c.Expected.NoteText {
		found := false
		for _, n := range r.Notes {
			found = found || (n.Code == code && strings.Contains(n.Message, words))
		}
		if !found {
			t.Errorf("no %s note holds %q in %v", code, words, r.Notes)
		}
	}
	// Never translated silently: every approximate panel says why.
	if r.Grade == ir.GradeApproximate && len(r.Notes) == 0 {
		t.Error("approximate with no notes")
	}

	// The Grafana dashboard carries the targets with their data source.
	g, err := grafana.Render(tr)
	if err != nil {
		t.Fatal(err)
	}
	var gd struct {
		Panels []struct {
			Type        string `json:"type"`
			FieldConfig *struct {
				Defaults map[string]any `json:"defaults"`
			} `json:"fieldConfig"`
			Targets []struct {
				Datasource struct{ Type string } `json:"datasource"`
			} `json:"targets"`
		} `json:"panels"`
	}
	if err := json.Unmarshal(g.JSON, &gd); err != nil || len(gd.Panels) != 1 {
		t.Fatalf("grafana: %v, %d panels", err, len(gd.Panels))
	}
	gp := gd.Panels[0]
	if c.Expected.Grade == ir.GradeManual {
		if gp.Type != "text" {
			t.Errorf("grafana panel type %s, want text for a manual panel", gp.Type)
		}
	} else {
		for i, tg := range gp.Targets {
			if tg.Datasource.Type != c.Expected.Targets[i].Datasource {
				t.Errorf("grafana target %d data source %s", i, tg.Datasource.Type)
			}
		}
		unit := ""
		if gp.FieldConfig != nil {
			unit, _ = gp.FieldConfig.Defaults["unit"].(string)
		}
		if unit != c.Expected.Unit {
			t.Errorf("grafana unit %q, want %q", unit, c.Expected.Unit)
		}
	}

	checkPersesEvents(t, c, *a, r)

	// Formats without Loki and Tempo panels keep the panel as text, and
	// say so.
	plain, err := prometheus.TranslateDashboard(*a, prometheus.Options{})
	if err != nil {
		t.Fatal(err)
	}
	pr := plain.Panels[0].Result
	if pr.Grade != ir.GradeManual || len(pr.Targets) != 0 {
		t.Errorf("without the Events hook: grade %s, %d targets; want manual text", pr.Grade, len(pr.Targets))
	}
	if a.Panels[0].Grade != ir.GradeManual && !hasCode(pr.Notes, prometheus.NoteEventPanelText) {
		t.Errorf("without the Events hook: notes %v lack %s", pr.Notes, prometheus.NoteEventPanelText)
	}
}

func boolText(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func hasCode(ns []ir.Note, code string) bool {
	for _, n := range ns {
		if n.Code == code {
			return true
		}
	}
	return false
}

// checkPersesEvents checks the Perses path against the Grafana one: a log
// panel has the same LogQL with Perses's windows and a Loki query plugin;
// a span panel is text with SPAN_PANEL_UNSUPPORTED.
func checkPersesEvents(t *testing.T, c dashEventCase, a ir.Asset, g prometheus.PanelResult) {
	t.Helper()
	tr, err := prometheus.TranslateDashboard(a, prometheus.Options{Events: perses.TranslateEvents})
	if err != nil {
		t.Fatal(err)
	}
	r := tr.Panels[0].Result
	spans := false
	for _, tg := range g.Targets {
		spans = spans || tg.Datasource == "tempo"
	}
	switch {
	case g.Grade == ir.GradeManual:
		if r.Grade != ir.GradeManual {
			t.Errorf("perses: grade %s, want manual as in Grafana", r.Grade)
		}
		return
	case spans:
		if r.Grade != ir.GradeManual || !hasCode(r.Notes, events.NoteSpanPanelUnsupported) {
			t.Errorf("perses: span panel grade %s, notes %v; want manual with %s", r.Grade, r.Notes, events.NoteSpanPanelUnsupported)
		}
		return
	}
	if r.Grade != g.Grade || len(r.Targets) != len(g.Targets) {
		t.Fatalf("perses: grade %s, %d targets; want %s, %d", r.Grade, len(r.Targets), g.Grade, len(g.Targets))
	}
	// Perses's windows, and its own variable form: ${name} where Grafana
	// has ${name:regex} (see perses_variable_fill_test.go).
	windows := strings.NewReplacer("[$__auto]", "[1m]", "[$__range]", "[${__range_ms}ms]", ":regex}", "}")
	for i, tg := range r.Targets {
		if want := windows.Replace(g.Targets[i].Expr); tg.Expr != want || tg.Datasource != "loki" {
			t.Errorf("perses target %d: %s %s, want loki %s", i, tg.Datasource, tg.Expr, want)
		}
	}
	p, err := perses.Render(tr, perses.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var pd struct {
		Spec struct {
			Panels map[string]struct {
				Spec struct {
					Plugin  struct{ Kind string } `json:"plugin"`
					Queries []struct {
						Kind string `json:"kind"`
						Spec struct {
							Plugin struct{ Kind string } `json:"plugin"`
						} `json:"spec"`
					} `json:"queries"`
				} `json:"spec"`
			} `json:"panels"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(p.JSON, &pd); err != nil || len(pd.Spec.Panels) != 1 {
		t.Fatalf("perses: %v, %d panels", err, len(pd.Spec.Panels))
	}
	for _, pp := range pd.Spec.Panels {
		wantQuery := "LokiTimeSeriesQuery"
		if c.Source.Widget["type"] == "log_stream" {
			wantQuery = "LokiLogQuery"
			if pp.Spec.Plugin.Kind != "LogsTable" {
				t.Errorf("perses panel %s, want LogsTable", pp.Spec.Plugin.Kind)
			}
		}
		if len(pp.Spec.Queries) == 0 {
			t.Fatal("perses panel has no query")
		}
		for _, q := range pp.Spec.Queries {
			if q.Spec.Plugin.Kind != wantQuery {
				t.Errorf("perses query %s, want %s", q.Spec.Plugin.Kind, wantQuery)
			}
		}
	}
}
