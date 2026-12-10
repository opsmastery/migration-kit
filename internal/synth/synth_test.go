package synth

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/opsmastery/migration-kit/internal/lang"
)

// Same n, same output; a smaller n gives a prefix of a larger one.
func TestDeterministicPrefixes(t *testing.T) {
	if !reflect.DeepEqual(Monitors(50), Monitors(80)[:50]) {
		t.Error("Monitors(50) is not a prefix of Monitors(80)")
	}
	if !reflect.DeepEqual(Dashboards(7), Dashboards(12)[:7]) {
		t.Error("Dashboards(7) is not a prefix of Dashboards(12)")
	}
	if !reflect.DeepEqual(SLOs(4), SLOs(9)[:4]) {
		t.Error("SLOs(4) is not a prefix of SLOs(9)")
	}
	if len(Monitors(0)) != 0 || len(Dashboards(0)) != 0 || len(SLOs(0)) != 0 {
		t.Error("n=0 must give nothing")
	}
}

func TestNamesAreUnique(t *testing.T) {
	seen := map[string]bool{}
	check := func(name string) {
		if seen[name] {
			t.Errorf("duplicate name %q", name)
		}
		seen[name] = true
	}
	for _, m := range Monitors(500) {
		check("m:" + m.Name)
	}
	for _, d := range Dashboards(200) {
		check("d:" + d.Title)
	}
	for _, s := range SLOs(200) {
		check("s:" + s.Name)
	}
}

// Every metric query in generated dashboards and SLOs parses, with the
// dashboard template variable replaced by a value.
func TestGeneratedQueriesParse(t *testing.T) {
	parse := func(where, q string) {
		q = strings.ReplaceAll(q, "$env", "env:prod")
		if strings.HasPrefix(q, "top(") {
			return // toplist wrapper: parsed by the M2 dashboard reader
		}
		if _, err := lang.ParseDatadogQuery(q); err != nil {
			t.Errorf("%s: %q: %v", where, q, err)
		}
	}
	for _, d := range Dashboards(24) {
		for _, w := range d.Widgets {
			def := w["definition"].(map[string]any)
			reqs, _ := def["requests"].([]map[string]any)
			for _, r := range reqs {
				if q, ok := r["q"].(string); ok {
					parse(d.Title, q)
				}
				if qs, ok := r["queries"].([]map[string]any); ok {
					for _, mq := range qs {
						parse(d.Title, mq["query"].(string))
					}
				}
			}
		}
	}
	for _, s := range SLOs(24) {
		parse(s.Name, s.Query.Numerator)
		parse(s.Name, s.Query.Denominator)
	}
}

func TestShapes(t *testing.T) {
	for _, d := range Dashboards(10) {
		if d.LayoutType != "ordered" || len(d.Widgets) < 3 || len(d.Widgets) > 5 {
			t.Errorf("%s: layout %q, %d widgets", d.Title, d.LayoutType, len(d.Widgets))
		}
		if _, err := json.Marshal(d); err != nil {
			t.Error(err)
		}
	}
	for _, s := range SLOs(10) {
		if s.Type != "metric" || len(s.Thresholds) != 1 || s.Thresholds[0].Target >= 100 {
			t.Errorf("%s: %+v", s.Name, s)
		}
		if w := s.Thresholds[0].Warning; w != nil && (*w <= s.Thresholds[0].Target || *w >= 100) {
			t.Errorf("%s: warning %v must sit between the target and 100", s.Name, *w)
		}
	}
}
