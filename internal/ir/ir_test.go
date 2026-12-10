package ir

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func asset(id string, g Grade, notes ...Note) Asset {
	return Asset{
		ID:     id,
		Kind:   KindMonitor,
		Origin: Origin{Vendor: "datadog", ID: id},
		Grade:  g,
		Notes:  notes,
	}
}

func TestParseGrade(t *testing.T) {
	for _, s := range []string{"exact", "approximate", "manual", "retire"} {
		g, err := ParseGrade(s)
		if err != nil || string(g) != s {
			t.Errorf("ParseGrade(%q) = %q, %v", s, g, err)
		}
	}
	if _, err := ParseGrade("close-enough"); err == nil {
		t.Error("expected error for unknown grade")
	}
}

func TestValidateStructure(t *testing.T) {
	cases := []struct {
		name string
		a    Asset
		want string
	}{
		{"no id", Asset{Kind: KindMonitor, Origin: Origin{Vendor: "x"}}, "no id"},
		{"bad kind", Asset{ID: "a", Kind: "notebook", Origin: Origin{Vendor: "x"}}, "unknown kind"},
		{"no vendor", Asset{ID: "a", Kind: KindSLO}, "no vendor"},
		{"bad grade", Asset{ID: "a", Kind: KindSLO, Origin: Origin{Vendor: "x"}, Grade: "meh"}, "unknown grade"},
	}
	for _, c := range cases {
		err := c.a.Validate()
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want error containing %q", c.name, err, c.want)
		}
	}
	if err := asset("ok", "").Validate(); err != nil {
		t.Errorf("ungraded asset should validate: %v", err)
	}
}

func TestValidateGradedNeverSilent(t *testing.T) {
	if err := asset("a", GradeExact).ValidateGraded(); err != nil {
		t.Errorf("exact without notes should pass: %v", err)
	}
	for _, g := range []Grade{GradeApproximate, GradeManual, GradeRetire} {
		if err := asset("a", g).ValidateGraded(); err == nil {
			t.Errorf("grade %s without a note should fail", g)
		}
		n := Note{Code: "why", Message: "explained"}
		if err := asset("a", g, n).ValidateGraded(); err != nil {
			t.Errorf("grade %s with a note should pass: %v", g, err)
		}
	}
	if err := asset("a", "").ValidateGraded(); err == nil {
		t.Error("ungraded asset should fail ValidateGraded")
	}
}

func TestSnapshotValidate(t *testing.T) {
	s := Snapshot{
		SchemaVersion: SchemaVersion,
		Vendor:        "datadog",
		ExtractedAt:   time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC),
		Assets:        []Asset{asset("a", ""), asset("b", "")},
	}
	if err := s.Validate(); err != nil {
		t.Fatalf("valid snapshot rejected: %v", err)
	}
	s.Assets = append(s.Assets, asset("a", ""))
	if err := s.Validate(); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("duplicate id not caught: %v", err)
	}
	s.Assets = s.Assets[:2]
	s.SchemaVersion = "other"
	if err := s.Validate(); err == nil {
		t.Error("wrong schema version not caught")
	}
}

func TestSnapshotJSONRoundTrip(t *testing.T) {
	expr := Expr{Kind: ExprFunc, Name: "rate", Args: []Expr{{Kind: ExprMetric, Name: "http_requests_total"}}}
	in := Snapshot{
		SchemaVersion: SchemaVersion,
		Vendor:        "datadog",
		ExtractedAt:   time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC),
		Assets: []Asset{{
			ID: "m1", Kind: KindMonitor, Title: "High error rate",
			Origin:  Origin{Vendor: "datadog", ID: "123", Tags: []string{"team:payments"}},
			Queries: []Query{{Language: "datadogq", Text: "avg(last_5m):...", Signal: SignalMetrics, Expr: &expr}},
			Grade:   GradeApproximate,
			Notes:   []Note{{Code: "rollup", Message: "window differs"}},
			Raw:     json.RawMessage(`{"id":123}`),
		}},
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out Snapshot
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if err := out.Validate(); err != nil {
		t.Fatalf("round-tripped snapshot invalid: %v", err)
	}
	if out.Assets[0].Queries[0].Expr.Args[0].Name != "http_requests_total" {
		t.Errorf("expression lost in round trip: %+v", out.Assets[0].Queries[0].Expr)
	}
}

func TestValidatePanels(t *testing.T) {
	base := func() Asset {
		return Asset{ID: "d", Kind: KindDashboard, Origin: Origin{Vendor: "datadog"}, Panels: []Panel{
			{Type: PanelTimeseries, Queries: []PanelQuery{{Name: "a"}, {Name: "b"}}, Formulas: []string{"a / b"}},
			{Type: PanelGroup, Panels: []Panel{{Type: PanelText, Text: "hi"}}},
		}}
	}
	if err := base().Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*Asset){
		"unknown type":      func(a *Asset) { a.Panels[0].Type = "pie" },
		"bad grade":         func(a *Asset) { a.Panels[1].Panels[0].Grade = "great" },
		"duplicate name":    func(a *Asset) { a.Panels[0].Queries[1].Name = "a" },
		"empty name":        func(a *Asset) { a.Panels[0].Queries[0].Name = "" },
		"panels on monitor": func(a *Asset) { a.Kind = KindMonitor },
		"nested bad type":   func(a *Asset) { a.Panels[1].Panels[0].Type = "" },
	} {
		a := base()
		mutate(&a)
		if err := a.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
