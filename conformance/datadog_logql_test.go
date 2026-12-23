package conformance

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/lang"
	"github.com/opsmastery/migration-kit/internal/target/loki"
	"github.com/opsmastery/migration-kit/internal/target/tempo"
)

// eventCase is one log monitor (datadog-logql/) or trace-analytics monitor
// (datadog-traceql/) case. These cases have no fixture: there is no LogQL
// or TraceQL engine in the build, so no case can be graded exact.
type eventCase struct {
	Name   string `yaml:"name"`
	Source struct {
		Query   string `yaml:"query"`
		Monitor struct {
			Thresholds map[string]float64 `yaml:"thresholds"`
			NoData     bool               `yaml:"notify_no_data"`
		} `yaml:"monitor"`
	} `yaml:"source"`
	Expected struct {
		// LogQL: the critical and warning rule expressions.
		Expr        string `yaml:"expr"`
		WarningExpr string `yaml:"warning_expr"`
		// TraceQL: the span search and the metrics query.
		Search  string   `yaml:"search"`
		Metrics string   `yaml:"metrics"`
		Grade   ir.Grade `yaml:"grade"`
		Notes   []string `yaml:"notes"`
	} `yaml:"expected"`
}

func readEventCases(t *testing.T, dir string) map[string]eventCase {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no cases in %s: %v", dir, err)
	}
	out := map[string]eventCase{}
	names := map[string]string{}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var c eventCase
		dec := yaml.NewDecoder(strings.NewReader(string(data)))
		dec.KnownFields(true)
		if err := dec.Decode(&c); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if c.Name == "" || c.Source.Query == "" || !c.Expected.Grade.Valid() {
			t.Fatalf("%s: name, source.query and a valid expected.grade are required", file)
		}
		if c.Expected.Grade == ir.GradeExact {
			t.Fatalf("%s: exact needs fixture evaluation, which LogQL and TraceQL cases do not have", file)
		}
		if other, dup := names[c.Name]; dup {
			t.Fatalf("%s: name %q already used by %s", file, c.Name, other)
		}
		names[c.Name] = file
		out[strings.TrimSuffix(filepath.Base(file), ".yaml")] = c
	}
	return out
}

// eventAsset builds the asset the way the Datadog reader does for a log or
// trace-analytics monitor.
func eventAsset(t *testing.T, c eventCase, monType string, signal ir.Signal) ir.Asset {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"id": "1", "name": c.Name, "type": monType, "query": c.Source.Query,
		"options": map[string]any{"thresholds": c.Source.Monitor.Thresholds, "notify_no_data": c.Source.Monitor.NoData},
	})
	if err != nil {
		t.Fatal(err)
	}
	a := ir.Asset{
		ID: "datadog-monitor-1", Kind: ir.KindMonitor, Title: c.Name,
		Origin:  ir.Origin{Vendor: "datadog", ID: "1", Name: c.Name},
		Queries: []ir.Query{{Language: "datadog-query", Text: c.Source.Query, Signal: signal}},
		Raw:     raw,
		Grade:   ir.GradeApproximate,
		Notes:   []ir.Note{{Code: "QUERY_PARSED_UNVERIFIED", Message: "parsed"}},
	}
	if _, err := lang.ParseDatadogEventMonitor(c.Source.Query); err != nil {
		if errors.Is(err, lang.ErrNotEventMonitor) {
			t.Fatalf("%q is not a logs(...) or trace-analytics(...) query", c.Source.Query)
		}
		a.Grade = ir.GradeManual
		a.Notes = []ir.Note{{Code: "QUERY_PARSE_ERROR", Message: err.Error()}}
	}
	return a
}

func checkGradeAndNotes(t *testing.T, c eventCase, in, out ir.Asset) {
	t.Helper()
	if out.Grade != c.Expected.Grade {
		t.Errorf("grade = %s, want %s", out.Grade, c.Expected.Grade)
	}
	// Notes the writer added, as a set.
	got := codes(out.Notes[len(in.Notes):])
	want := codes(notesOf(c.Expected.Notes))
	if !reflect.DeepEqual(got, want) {
		t.Errorf("writer notes = %v, want %v", got, want)
	}
	if err := out.ValidateGraded(); err != nil {
		t.Error(err)
	}
}

func notesOf(cs []string) []ir.Note {
	out := make([]ir.Note, len(cs))
	for i, c := range cs {
		out[i] = ir.Note{Code: c}
	}
	return out
}

func TestDatadogToLogQL(t *testing.T) {
	for name, c := range readEventCases(t, "datadog-logql") {
		t.Run(name, func(t *testing.T) {
			in := eventAsset(t, c, "log alert", ir.SignalLogs)
			if !loki.IsLogMonitor(in) {
				t.Fatal("not routed to the LogQL writer")
			}
			res, err := loki.WriteRules([]ir.Asset{in})
			if err != nil {
				t.Fatal(err)
			}
			var f struct {
				Groups []struct {
					Rules []struct {
						Expr string `yaml:"expr"`
					} `yaml:"rules"`
				} `yaml:"groups"`
			}
			if err := yaml.Unmarshal(res.RuleFile, &f); err != nil {
				t.Fatalf("rule file: %v", err)
			}
			var exprs []string
			for _, r := range f.Groups[0].Rules {
				exprs = append(exprs, r.Expr)
			}
			var want []string
			for _, e := range []string{c.Expected.Expr, c.Expected.WarningExpr} {
				if e != "" {
					want = append(want, e)
				}
			}
			if !reflect.DeepEqual(exprs, want) {
				t.Errorf("rules =\n  %q\nwant\n  %q", exprs, want)
			}
			checkGradeAndNotes(t, c, in, res.Assets[0])
		})
	}
}

func TestDatadogToTraceQL(t *testing.T) {
	for name, c := range readEventCases(t, "datadog-traceql") {
		t.Run(name, func(t *testing.T) {
			if c.Expected.Grade != ir.GradeManual {
				t.Fatal("trace-analytics monitors get no rule, so every case is manual")
			}
			in := eventAsset(t, c, "trace-analytics alert", ir.SignalTraces)
			if !tempo.IsTraceMonitor(in) {
				t.Fatal("not routed to the TraceQL writer")
			}
			res, err := tempo.TranslateMonitor(in)
			if err != nil {
				t.Fatal(err)
			}
			if res.Search != c.Expected.Search {
				t.Errorf("search =\n  %s\nwant\n  %s", res.Search, c.Expected.Search)
			}
			if res.Metrics != c.Expected.Metrics {
				t.Errorf("metrics =\n  %s\nwant\n  %s", res.Metrics, c.Expected.Metrics)
			}
			// The TraceQL a reviewer acts on is in the note.
			if res.Metrics != "" || res.Search != "" {
				found := false
				for _, n := range res.Asset.Notes {
					found = found || (n.Code == tempo.NoteNoRuler && strings.Contains(n.Message, res.Search))
				}
				if !found {
					t.Errorf("no %s note carrying the TraceQL: %+v", tempo.NoteNoRuler, res.Asset.Notes)
				}
			}
			checkGradeAndNotes(t, c, in, res.Asset)
		})
	}
}
