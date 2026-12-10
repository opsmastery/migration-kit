package mapping

import (
	"reflect"
	"strings"
	"testing"
)

// validPack is a small pack that passes every rule.
func validPack() Pack {
	return Pack{
		APIVersion: APIVersion,
		Kind:       Kind,
		Metadata: Metadata{
			Name:    "test-pack",
			Vendor:  "datadog",
			Sources: []Source{{ID: "src", Title: "Source", URL: "https://example.com/metrics"}},
		},
		Metrics: []Metric{
			{From: "a.gauge", FromType: "gauge", To: "a.gauge", ToType: "gauge", Unit: "1", Scale: 1, Sources: []string{"src"}},
		},
	}
}

func errStrings(errs []error) []string {
	var s []string
	for _, e := range errs {
		s = append(s, e.Error())
	}
	return s
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Pack)
		want   []string
	}{
		{"valid", func(*Pack) {}, nil},
		{"valid with every optional field", func(p *Pack) {
			p.Metadata.Description = "d"
			p.Attributes = []Rename{{From: "host", To: "host.name"}}
			p.Metrics[0] = Metric{
				From: "b.count", FromType: "count", To: "b.total", ToType: "sum", Monotonic: true,
				Unit: "{packets}", Scale: 1024, Where: map[string]string{"direction": "read"},
				Attributes: []Rename{{From: "core", To: "cpu"}}, Sources: []string{"src"}, Note: "n",
			}
		}, nil},
		{"wrong apiVersion and kind", func(p *Pack) { p.APIVersion, p.Kind = "v1", "Pack" }, []string{
			`apiVersion: must be "opsmk.dev/mapping/v1alpha1", got "v1"`,
			`kind: must be "MappingPack", got "Pack"`,
		}},
		{"missing name and vendor", func(p *Pack) { p.Metadata.Name, p.Metadata.Vendor = "", "" }, []string{
			"metadata.name: required",
			"metadata.vendor: required",
		}},
		{"unsupported vendor", func(p *Pack) { p.Metadata.Vendor = "newrelic" }, []string{
			`metadata.vendor: "newrelic" is not supported (allowed: datadog)`,
		}},
		{"bad sources", func(p *Pack) {
			p.Metadata.Sources = append(p.Metadata.Sources,
				Source{ID: "src", URL: "https://example.com"},
				Source{ID: "", URL: "ftp://example.com"},
				Source{ID: "nourl"})
		}, []string{
			`metadata.sources[1].id: duplicate "src"`,
			"metadata.sources[2].id: required",
			`metadata.sources[2].url: an http(s) URL is required, got "ftp://example.com"`,
			`metadata.sources[3].url: an http(s) URL is required, got ""`,
		}},
		{"bad pack-wide renames", func(p *Pack) {
			p.Attributes = []Rename{{From: "host", To: "Host.Name"}, {From: "host", To: "x"}, {To: "y"}}
		}, []string{
			`attributes[0].to: "Host.Name" is not a valid OTel attribute name`,
			`attributes[1].from: duplicate "host"`,
			"attributes[2].from: required",
		}},
		{"no metrics", func(p *Pack) { p.Metrics = nil }, []string{"metrics: at least one entry is required"}},
		{"duplicate from", func(p *Pack) { p.Metrics = append(p.Metrics, p.Metrics[0]) }, []string{
			"metrics[1] (a.gauge).from: duplicate of metrics[0]",
		}},
		{"empty entry", func(p *Pack) { p.Metrics[0] = Metric{} }, []string{
			"metrics[0].from: required",
			`metrics[0].from_type: "" is not one of gauge, count, rate, distribution`,
			`metrics[0].to: "" is not a valid OTel metric name`,
			`metrics[0].to_type: "" is not one of gauge, sum, histogram`,
			`metrics[0].unit: "" is not a valid UCUM unit`,
			"metrics[0].scale: must be a finite number greater than 0, got 0",
			"metrics[0].sources: at least one source is required",
		}},
		{"bad types", func(p *Pack) { p.Metrics[0].FromType, p.Metrics[0].ToType = "counter", "summary" }, []string{
			`metrics[0] (a.gauge).from_type: "counter" is not one of gauge, count, rate, distribution`,
			`metrics[0] (a.gauge).to_type: "summary" is not one of gauge, sum, histogram`,
		}},
		{"OTel name rules", func(p *Pack) { p.Metrics[0].To = "system..cpu" }, []string{
			`metrics[0] (a.gauge).to: "system..cpu" is not a valid OTel metric name`,
		}},
		{"OTel name must start with a letter", func(p *Pack) { p.Metrics[0].To = "1system.cpu" }, []string{
			`metrics[0] (a.gauge).to: "1system.cpu" is not a valid OTel metric name`,
		}},
		{"OTel name has no trailing dot", func(p *Pack) { p.Metrics[0].To = "system.cpu." }, []string{
			`metrics[0] (a.gauge).to: "system.cpu." is not a valid OTel metric name`,
		}},
		{"monotonic needs sum", func(p *Pack) { p.Metrics[0].Monotonic = true }, []string{
			"metrics[0] (a.gauge).monotonic: only allowed with to_type sum",
		}},
		{"bad units", func(p *Pack) { p.Metrics[0].Unit = "bytes per second" }, []string{
			`metrics[0] (a.gauge).unit: "bytes per second" is not a valid UCUM unit`,
		}},
		{"unbalanced annotation", func(p *Pack) { p.Metrics[0].Unit = "{packets" }, []string{
			`metrics[0] (a.gauge).unit: "{packets" is not a valid UCUM unit`,
		}},
		{"negative scale", func(p *Pack) { p.Metrics[0].Scale = -1 }, []string{
			"metrics[0] (a.gauge).scale: must be a finite number greater than 0, got -1",
		}},
		{"bad where", func(p *Pack) { p.Metrics[0].Where = map[string]string{"State": "x", "ok": ""} }, []string{
			`metrics[0] (a.gauge).where: "State" is not a valid OTel attribute name`,
			"metrics[0] (a.gauge).where.ok: value required",
		}},
		{"bad per-metric rename", func(p *Pack) { p.Metrics[0].Attributes = []Rename{{From: "a", To: "B"}} }, []string{
			`metrics[0] (a.gauge).attributes[0].to: "B" is not a valid OTel attribute name`,
		}},
		{"unknown source", func(p *Pack) { p.Metrics[0].Sources = []string{"src", "other"} }, []string{
			`metrics[0] (a.gauge).sources: "other" is not in metadata.sources`,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := validPack()
			tt.mutate(&p)
			if got := errStrings(p.Validate()); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("errors:\n got %q\nwant %q", got, tt.want)
			}
		})
	}
}

func TestUnitsAccepted(t *testing.T) {
	for _, u := range []string{"1", "By", "s", "ms", "By/s", "{thread}", "{packets}", "Hz", "%", "KiBy", "1/s", "{request}/s"} {
		p := validPack()
		p.Metrics[0].Unit = u
		if errs := p.Validate(); len(errs) > 0 {
			t.Errorf("unit %q rejected: %v", u, errs)
		}
	}
}

const minimalYAML = `apiVersion: opsmk.dev/mapping/v1alpha1
kind: MappingPack
metadata:
  name: test-pack
  vendor: datadog
  sources:
    - id: src
      url: https://example.com/metrics
metrics:
  - from: a.gauge
    from_type: gauge
    to: a.gauge
    to_type: gauge
    unit: "1"
    sources: [src]
`

func TestParse(t *testing.T) {
	p, err := Parse([]byte(minimalYAML))
	if err != nil {
		t.Fatal(err)
	}
	want := validPack()
	want.Metadata.Sources[0].Title = ""
	if !reflect.DeepEqual(p, want) {
		t.Errorf("got %+v\nwant %+v", p, want)
	}
	if p.Metrics[0].Scale != 1 {
		t.Errorf("missing scale must default to 1, got %v", p.Metrics[0].Scale)
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name, yaml, want string
	}{
		{"empty", "", "empty file"},
		{"unknown field", strings.Replace(minimalYAML, "    unit:", "    wher: x\n    unit:", 1), "field wher not found"},
		{"old singular source field", strings.Replace(minimalYAML, "sources: [src]", "source: src", 1), "field source not found"},
		{"explicit zero scale", strings.Replace(minimalYAML, "    unit:", "    scale: 0\n    unit:", 1), "scale: must be a finite number greater than 0, got 0"},
		{"two documents", minimalYAML + "---\n" + minimalYAML, "exactly one YAML document"},
		{"validation errors joined", strings.Replace(minimalYAML, "vendor: datadog", "vendor: x", 1), `metadata.vendor: "x" is not supported`},
		{"not YAML", "metrics: [", "mapping: yaml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.yaml))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want an error containing %q", err, tt.want)
			}
		})
	}
}

func TestMarshalCanonical(t *testing.T) {
	p := validPack()
	p.Metrics = append([]Metric{{
		From: "z.last", FromType: "rate", To: "z.last", ToType: "sum", Monotonic: true,
		Unit: "By", Scale: 1, Where: map[string]string{}, Sources: []string{"src"},
	}}, p.Metrics...)
	out, err := Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if strings.Index(s, "from: a.gauge") > strings.Index(s, "from: z.last") {
		t.Error("metrics must be sorted by from")
	}
	for _, absent := range []string{"scale:", "where:", "monotonic: false", "attributes:", "note:", "description:"} {
		if strings.Contains(s, absent) {
			t.Errorf("default %q must be left out:\n%s", absent, s)
		}
	}
	if !strings.Contains(s, "monotonic: true") {
		t.Error("monotonic: true must be written")
	}
	back, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Marshal(back)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != s {
		t.Errorf("second Marshal differs:\n%s\n---\n%s", s, again)
	}
}

func TestMarshalDoesNotReorderInput(t *testing.T) {
	p := validPack()
	p.Metrics = append([]Metric{{From: "z", FromType: "gauge", To: "z", ToType: "gauge", Unit: "1", Scale: 1, Sources: []string{"src"}}}, p.Metrics...)
	if _, err := Marshal(p); err != nil {
		t.Fatal(err)
	}
	if p.Metrics[0].From != "z" {
		t.Error("Marshal sorted its input")
	}
}

func TestMarshalRejectsInvalid(t *testing.T) {
	p := validPack()
	p.Kind = "x"
	if _, err := Marshal(p); err == nil {
		t.Error("Marshal must refuse an invalid pack")
	}
}
