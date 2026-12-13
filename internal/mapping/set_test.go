package mapping

import (
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func packYAML(name, from string) string {
	y := strings.Replace(minimalYAML, "name: test-pack", "name: "+name, 1)
	return strings.Replace(y, "from: a.gauge", "from: "+from, 1)
}

func TestLoad(t *testing.T) {
	fsys := fstest.MapFS{
		"m/datadog/one.yaml": {Data: []byte(packYAML("one", "a.one"))},
		"m/datadog/two.yaml": {Data: []byte(packYAML("two", "a.two"))},
		"m/README.md":        {Data: []byte("not a pack")},
		"m/datadog/old.yml":  {Data: []byte("ignored: only .yaml is loaded")},
	}
	s, err := Load(fsys, "m")
	if err != nil {
		t.Fatal(err)
	}
	if got := len(s.Packs()); got != 2 || s.Len() != 2 {
		t.Fatalf("got %d packs, %d entries; want 2, 2", got, s.Len())
	}
	e, ok := s.Lookup("datadog", "a.two")
	if !ok || e.Pack != "two" || e.Vendor != "datadog" || e.To != "a.gauge" {
		t.Errorf("Lookup = %+v, %v", e, ok)
	}
	if _, ok := s.Lookup("datadog", "a.three"); ok {
		t.Error("unknown name must not be found")
	}
	if _, ok := s.Lookup("newrelic", "a.one"); ok {
		t.Error("lookup must be per vendor")
	}
}

func TestLoadReportsEveryBadFile(t *testing.T) {
	fsys := fstest.MapFS{
		"m/a.yaml": {Data: []byte(strings.Replace(minimalYAML, "kind: MappingPack", "kind: X", 1))},
		"m/b.yaml": {Data: []byte("metrics: [")},
		"m/c.yaml": {Data: []byte(packYAML("ok", "a.ok"))},
	}
	_, err := Load(fsys, "m")
	if err == nil {
		t.Fatal("want an error")
	}
	for _, want := range []string{"m/a.yaml:", `kind: must be "MappingPack"`, "m/b.yaml:"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestLoadMissingDir(t *testing.T) {
	if _, err := Load(fstest.MapFS{}, "nope"); err == nil {
		t.Error("a missing directory must be an error")
	}
}

func TestConflicts(t *testing.T) {
	tests := []struct {
		name string
		fs   fstest.MapFS
		want string
	}{
		{"same metric in two packs", fstest.MapFS{
			"m/a.yaml": {Data: []byte(packYAML("one", "a.same"))},
			"m/b.yaml": {Data: []byte(packYAML("two", "a.same"))},
		}, `datadog metric "a.same" is mapped by both pack "one" and pack "two"`},
		{"same pack name", fstest.MapFS{
			"m/a.yaml": {Data: []byte(packYAML("dup", "a.one"))},
			"m/b.yaml": {Data: []byte(packYAML("dup", "a.two"))},
		}, `pack "dup": metadata.name is used by another pack`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(tt.fs, "m")
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}

func TestNewSetValidates(t *testing.T) {
	p := validPack()
	p.Metrics[0].Unit = ""
	if _, err := NewSet(p); err == nil {
		t.Error("NewSet must validate packs built in code")
	}
}

func TestSimple(t *testing.T) {
	base := Entry{Metric: Metric{From: "x", FromType: "gauge", To: "x", ToType: "gauge", Unit: "1", Scale: 1}}
	tests := []struct {
		name       string
		mutate     func(*Entry)
		simple     bool
		transforms []string
	}{
		{"gauge to gauge", func(*Entry) {}, true, nil},
		{"gauge to non-monotonic sum", func(e *Entry) { e.ToType = "sum" }, true, nil},
		// Compatible types, but a bare query would read the cumulative total.
		{"count to monotonic sum", func(e *Entry) { e.FromType, e.ToType, e.Monotonic = "count", "sum", true }, false, []string{"read the cumulative counter with increase() over the query interval"}},
		{"rate to monotonic sum", func(e *Entry) { e.FromType, e.ToType, e.Monotonic = "rate", "sum", true }, false, []string{"read the cumulative counter with rate()"}},
		{"scale", func(e *Entry) { e.Scale = 0.01 }, false, []string{"scale by 0.01"}},
		{"where", func(e *Entry) { e.Where = map[string]string{"state": "user", "cpu": "0"} }, false, []string{"select cpu=0,state=user"}},
		{"per-metric rename", func(e *Entry) { e.Attributes = []Rename{{From: "a", To: "b"}} }, false, []string{"rename attributes"}},
		{"pack-wide rename", func(e *Entry) { e.PackAttributes = []Rename{{From: "host", To: "host.name"}} }, false, []string{"rename attributes"}},
		{"gauge to monotonic sum", func(e *Entry) { e.ToType, e.Monotonic = "sum", true }, false, []string{"convert gauge to monotonic sum"}},
		{"count to non-monotonic sum", func(e *Entry) { e.FromType, e.ToType = "count", "sum" }, false, []string{"convert count to non-monotonic sum"}},
		{"count to gauge", func(e *Entry) { e.FromType = "count" }, false, []string{"convert count to gauge"}},
		{"distribution to histogram", func(e *Entry) { e.FromType, e.ToType = "distribution", "histogram" }, false, []string{"read the histogram's buckets, sum and count"}},
		{"distribution to gauge", func(e *Entry) { e.FromType = "distribution" }, false, []string{"convert distribution to gauge"}},
		{"several", func(e *Entry) { e.Scale, e.Where = 1024, map[string]string{"direction": "read"} }, false, []string{"scale by 1024", "select direction=read"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := base
			tt.mutate(&e)
			if got := e.Simple(); got != tt.simple {
				t.Errorf("Simple() = %v, want %v", got, tt.simple)
			}
			if got := e.Transforms(); !reflect.DeepEqual(got, tt.transforms) {
				t.Errorf("Transforms() = %q, want %q", got, tt.transforms)
			}
		})
	}
}
