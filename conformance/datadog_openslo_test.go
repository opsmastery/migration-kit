package conformance

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/lang"
	"github.com/opsmastery/migration-kit/internal/target/openslo"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

// sloCase is one Datadog SLO and the OpenSLO documents it must give. See
// README.md ("Datadog SLOs to OpenSLO").
type sloCase struct {
	Name   string `yaml:"name"`
	Source struct {
		// SLO is the Datadog SLO as the API returns it (id is set by the
		// runner).
		SLO struct {
			Name  string   `yaml:"name" json:"name"`
			Type  string   `yaml:"type" json:"type"`
			Tags  []string `yaml:"tags" json:"tags,omitempty"`
			Query *struct {
				Numerator   string `yaml:"numerator" json:"numerator"`
				Denominator string `yaml:"denominator" json:"denominator"`
			} `yaml:"query" json:"query,omitempty"`
			Thresholds []struct {
				Target    float64  `yaml:"target" json:"target"`
				Timeframe string   `yaml:"timeframe" json:"timeframe"`
				Warning   *float64 `yaml:"warning" json:"warning,omitempty"`
			} `yaml:"thresholds" json:"thresholds,omitempty"`
		} `yaml:"slo"`
	} `yaml:"source"`
	Expected struct {
		Grade ir.Grade    `yaml:"grade"`
		Notes []string    `yaml:"notes"`
		Files []sloExpect `yaml:"files"`
	} `yaml:"expected"`
}

type sloExpect struct {
	Name       string             `yaml:"name"`
	Service    string             `yaml:"service"`
	Good       string             `yaml:"good"`
	Bad        string             `yaml:"bad"`
	Total      string             `yaml:"total"`
	Window     string             `yaml:"window"`
	Objectives map[string]float64 `yaml:"objectives"`
}

func TestDatadogToOpenSLO(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("datadog-openslo", "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no cases found: %v", err)
	}
	names := map[string]string{}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var c sloCase
		dec := yaml.NewDecoder(strings.NewReader(string(data)))
		dec.KnownFields(true)
		if err := dec.Decode(&c); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if c.Name == "" || !c.Expected.Grade.Valid() || c.Expected.Grade == ir.GradeExact {
			t.Fatalf("%s: name and an expected.grade of approximate or manual are required", file)
		}
		if (c.Expected.Grade == ir.GradeManual) != (len(c.Expected.Files) == 0) {
			t.Fatalf("%s: a manual case has no files, any other has at least one", file)
		}
		if other, dup := names[c.Name]; dup {
			t.Fatalf("%s: name %q already used by %s", file, c.Name, other)
		}
		names[c.Name] = file
		id := strings.TrimSuffix(filepath.Base(file), ".yaml")
		t.Run(id, func(t *testing.T) { runSLOCase(t, id, c) })
	}
}

// sloAsset builds the asset the way the Datadog reader does: both queries
// parsed (or the asset manual), the SLO attached as raw JSON.
func sloAsset(t *testing.T, id string, c sloCase) ir.Asset {
	t.Helper()
	s := c.Source.SLO
	a := ir.Asset{ID: "datadog-slo-" + id, Kind: ir.KindSLO, Title: s.Name, Grade: ir.GradeManual,
		Origin: ir.Origin{Vendor: "datadog", ID: id, Name: s.Name, URL: "https://app.datadoghq.com/slo/" + id, Tags: s.Tags},
		Notes:  []ir.Note{{Code: "READER", Message: "built by the conformance runner"}}}
	if s.Type == "metric" && s.Query != nil {
		a.Grade = ir.GradeApproximate
		for _, q := range []string{s.Query.Numerator, s.Query.Denominator} {
			e, err := lang.ParseDatadogQuery(q)
			if err != nil {
				a.Grade = ir.GradeManual
			}
			a.Queries = append(a.Queries, ir.Query{Language: "datadog-query", Text: q, Signal: ir.SignalMetrics, Expr: e})
		}
	}
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	a.Raw = raw
	return a
}

func runSLOCase(t *testing.T, id string, c sloCase) {
	asset := sloAsset(t, id, c)
	res, err := openslo.Translate(asset, prometheus.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := res.Asset.ValidateGraded(); err != nil {
		t.Error(err)
	}
	if res.Asset.Grade != c.Expected.Grade {
		t.Errorf("grade = %s, want %s", res.Asset.Grade, c.Expected.Grade)
	}
	got := map[string]bool{}
	for _, n := range res.Asset.Notes[len(asset.Notes):] {
		got[n.Code] = true
	}
	want := map[string]bool{}
	for _, n := range c.Expected.Notes {
		want[n] = true
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("writer notes = %v, want %v", keys(got), keys(want))
	}
	if len(res.Files) != len(c.Expected.Files) {
		t.Fatalf("%d files, want %d", len(res.Files), len(c.Expected.Files))
	}
	for i, f := range res.Files {
		var d struct {
			Metadata struct {
				Name string `yaml:"name"`
			} `yaml:"metadata"`
			Spec struct {
				Service   string `yaml:"service"`
				Indicator struct {
					Spec struct {
						RatioMetric struct {
							Counter          bool `yaml:"counter"`
							Good, Bad, Total *struct {
								MetricSource struct {
									Type string            `yaml:"type"`
									Spec map[string]string `yaml:"spec"`
								} `yaml:"metricSource"`
							}
						} `yaml:"ratioMetric"`
					} `yaml:"spec"`
				} `yaml:"indicator"`
				TimeWindow []struct {
					Duration  string `yaml:"duration"`
					IsRolling bool   `yaml:"isRolling"`
				} `yaml:"timeWindow"`
				BudgetingMethod string `yaml:"budgetingMethod"`
				Objectives      []struct {
					DisplayName string  `yaml:"displayName"`
					Target      float64 `yaml:"target"`
				} `yaml:"objectives"`
			} `yaml:"spec"`
		}
		if err := yaml.Unmarshal(f.YAML, &d); err != nil {
			t.Fatalf("file %d: %v", i, err)
		}
		w := c.Expected.Files[i]
		rm := d.Spec.Indicator.Spec.RatioMetric
		q := func(m *struct {
			MetricSource struct {
				Type string            `yaml:"type"`
				Spec map[string]string `yaml:"spec"`
			} `yaml:"metricSource"`
		}) string {
			if m == nil {
				return ""
			}
			if m.MetricSource.Type != "Prometheus" {
				t.Errorf("file %d: metric source %q", i, m.MetricSource.Type)
			}
			return m.MetricSource.Spec["query"]
		}
		objectives := map[string]float64{}
		for _, o := range d.Spec.Objectives {
			objectives[o.DisplayName] = o.Target
		}
		gotE := sloExpect{Name: d.Metadata.Name, Service: d.Spec.Service, Good: q(rm.Good), Bad: q(rm.Bad), Total: q(rm.Total), Objectives: objectives}
		if len(d.Spec.TimeWindow) == 1 && d.Spec.TimeWindow[0].IsRolling {
			gotE.Window = d.Spec.TimeWindow[0].Duration
		}
		if !reflect.DeepEqual(gotE, w) {
			t.Errorf("file %d:\n got %+v\nwant %+v", i, gotE, w)
		}
		if rm.Counter || d.Spec.BudgetingMethod != "Occurrences" {
			t.Errorf("file %d: counter %v, budgeting %q", i, rm.Counter, d.Spec.BudgetingMethod)
		}
		for _, p := range []string{gotE.Good, gotE.Bad, gotE.Total} {
			if p != "" {
				if _, err := prometheus.ParsePromQL(p); err != nil {
					t.Errorf("file %d: %q does not parse: %v", i, p, err)
				}
			}
		}
	}
	if bin := os.Getenv("OSLO"); bin != "" && len(res.Files) > 0 {
		dir := t.TempDir()
		args := []string{"validate"}
		for _, f := range res.Files {
			p := filepath.Join(dir, f.Name+".yaml")
			if err := os.WriteFile(p, f.YAML, 0o644); err != nil {
				t.Fatal(err)
			}
			args = append(args, "-f", p)
		}
		if out, err := exec.Command(bin, args...).CombinedOutput(); err != nil {
			t.Errorf("oslo validate: %v\n%s", err, out)
		}
	}
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
