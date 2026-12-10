package openslo

import (
	"encoding/json"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/lang"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

var update = flag.Bool("update", false, "rewrite the golden file")

func corpus(t *testing.T) []ir.Asset {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "datadog", "slos-snapshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	var snap ir.Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	return snap.Assets
}

func codes(a ir.Asset) map[string]bool {
	m := map[string]bool{}
	for _, n := range a.Notes {
		m[n.Code] = true
	}
	return m
}

func TestCorpus(t *testing.T) {
	var all []File
	for _, a := range corpus(t) {
		res, err := Translate(a, prometheus.Options{})
		if err != nil {
			t.Fatalf("%s: %v", a.ID, err)
		}
		if err := res.Asset.ValidateGraded(); err != nil {
			t.Errorf("%s: %v", a.ID, err)
		}
		if (res.Asset.Grade == ir.GradeManual) != (len(res.Files) == 0) {
			t.Errorf("%s: grade %s with %d files", a.ID, res.Asset.Grade, len(res.Files))
		}
		all = append(all, res.Files...)
		switch a.Origin.ID {
		case "a1b2c3d4e5f60718293a4b5c6d7e8f90": // checkout: total - errors, 30d with warning and 7d
			if len(res.Files) != 2 {
				t.Fatalf("checkout: %d files", len(res.Files))
			}
			var d doc
			if err := yaml.Unmarshal(res.Files[0].YAML, &d); err != nil {
				t.Fatal(err)
			}
			rm := d.Spec.Indicator.Spec.RatioMetric
			if rm.Bad == nil || rm.Good != nil || rm.Counter {
				t.Errorf("checkout: want bad, no good, counter false: %+v", rm)
			}
			if len(d.Spec.Objectives) != 2 || d.Spec.Objectives[0].Target != 0.999 || d.Spec.Objectives[1].Target != 0.9995 {
				t.Errorf("checkout objectives: %+v", d.Spec.Objectives)
			}
			if d.Spec.Service != "checkout" || d.Spec.TimeWindow[0].Duration != "30d" {
				t.Errorf("checkout: service %q, window %+v", d.Spec.Service, d.Spec.TimeWindow)
			}
			golden(t, res.Files[0].YAML)
		case "b2c3d4e5f60718293a4b5c6d7e8f90a1": // frontend: good over total, no service tag
			if len(res.Files) != 1 || !strings.Contains(string(res.Files[0].YAML), "good:") || !codes(res.Asset)[NoteServiceUnknown] {
				t.Errorf("frontend: %d files, notes %v", len(res.Files), codes(res.Asset))
			}
		case "c3d4e5f60718293a4b5c6d7e8f90a1b2": // monitor SLO
			if res.Asset.Grade != ir.GradeManual {
				t.Errorf("monitor SLO: grade %s", res.Asset.Grade)
			}
		}
	}
	names := map[string]bool{}
	for _, f := range all {
		if names[f.Name] {
			t.Errorf("duplicate name %s", f.Name)
		}
		names[f.Name] = true
	}
	oslo(t, all)
}

// golden pins one document, checked by hand against the OpenSLO v1 spec.
func golden(t *testing.T, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", "checkout-30d.yaml")
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (go test -update)", err)
	}
	if string(got) != string(want) {
		t.Errorf("checkout 30d document differs from %s:\n%s", path, got)
	}
}

// oslo validates the files with the OpenSLO CLI when OSLO names it.
func oslo(t *testing.T, files []File) {
	t.Helper()
	bin := os.Getenv("OSLO")
	if len(files) == 0 {
		return
	}
	if bin == "" {
		t.Log("OSLO not set: skipping oslo validate")
		return
	}
	dir := t.TempDir()
	args := []string{"validate"}
	for _, f := range files {
		p := filepath.Join(dir, f.Name+".yaml")
		if err := os.WriteFile(p, f.YAML, 0o644); err != nil {
			t.Fatal(err)
		}
		args = append(args, "-f", p)
	}
	out, err := exec.Command(bin, args...).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "Valid") {
		t.Errorf("oslo validate: %v\n%s", err, out)
	}
}

// slo builds a metric SLO asset the way the reader does.
func slo(t *testing.T, id, num, den string, raw string) ir.Asset {
	t.Helper()
	a := ir.Asset{ID: "datadog-slo-" + id, Kind: ir.KindSLO, Title: "Test " + id, Grade: ir.GradeApproximate,
		Origin: ir.Origin{Vendor: "datadog", ID: id, URL: "https://app.datadoghq.com/slo/" + id},
		Notes:  []ir.Note{{Code: "QUERY_PARSED", Message: "parsed"}}, Raw: json.RawMessage(raw)}
	for _, q := range []string{num, den} {
		e, err := lang.ParseDatadogQuery(q)
		if err != nil {
			t.Fatal(err)
		}
		a.Queries = append(a.Queries, ir.Query{Language: "datadog-query", Text: q, Signal: ir.SignalMetrics, Expr: e})
	}
	return a
}

func TestShapes(t *testing.T) {
	den := "sum:req.total{service:api}.as_count()"
	tags := `"tags":["service:api"]`
	cases := []struct {
		name, num, raw string
		grade          ir.Grade
		files          int
		note           string
	}{
		{"custom timeframe only", "sum:req.ok{service:api}.as_count()", `{"type":"metric",` + tags + `,"thresholds":[{"target":99,"timeframe":"custom"}]}`, ir.GradeManual, 0, NoteTimeframeUnsupported},
		{"custom and 7d", "sum:req.ok{service:api}.as_count()", `{"type":"metric",` + tags + `,"thresholds":[{"target":99,"timeframe":"custom"},{"target":99,"timeframe":"7d"}]}`, ir.GradeApproximate, 1, NoteTimeframeUnsupported},
		{"repeated timeframe", "sum:req.ok{service:api}.as_count()", `{"type":"metric",` + tags + `,"thresholds":[{"target":99,"timeframe":"7d"},{"target":99.9,"timeframe":"7d"}]}`, ir.GradeApproximate, 1, NoteTimeframeRepeated},
		{"no thresholds", "sum:req.ok{service:api}.as_count()", `{"type":"metric",` + tags + `}`, ir.GradeManual, 0, NoteNoThresholds},
		{"difference from another total stays good", "sum:other.total{service:api}.as_count() - sum:req.err{service:api}.as_count()", `{"type":"metric",` + tags + `,"thresholds":[{"target":99.5,"timeframe":"30d"}]}`, ir.GradeApproximate, 1, NoteRatioFromIncrease},
		{"untranslatable numerator", "top(sum:req.ok{service:api} by {host}.as_count(), 5, 'mean', 'desc')", `{"type":"metric",` + tags + `,"thresholds":[{"target":99,"timeframe":"7d"}]}`, ir.GradeManual, 0, NoteQueryUntranslated},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := Translate(slo(t, "abc", c.num, den, c.raw), prometheus.Options{})
			if err != nil {
				t.Fatal(err)
			}
			if res.Asset.Grade != c.grade || len(res.Files) != c.files || !codes(res.Asset)[c.note] {
				t.Errorf("grade %s, %d files, notes %v", res.Asset.Grade, len(res.Files), codes(res.Asset))
			}
			if err := res.Asset.ValidateGraded(); err != nil {
				t.Error(err)
			}
			if c.name == "difference from another total stays good" && !strings.Contains(string(res.Files[0].YAML), "good:") {
				t.Errorf("want good:\n%s", res.Files[0].YAML)
			}
			oslo(t, res.Files)
		})
	}
}

func TestName(t *testing.T) {
	a := ir.Asset{Origin: ir.Origin{Vendor: "datadog", ID: "AbC_123"}}
	if got := Name(a, "30d"); !strings.HasPrefix(got, "opsmk-datadog-abc-123-") || !strings.HasSuffix(got, "-30d") || len(got) != len("opsmk-datadog-abc-123-")+8+4 {
		t.Errorf("Name = %q, want the cleaned id, a hash and the window", got)
	}
	plain := ir.Asset{Origin: ir.Origin{Vendor: "datadog", ID: "a1b2c3d4e5f60718293a4b5c6d7e8f90"}}
	if got := Name(plain, "7d"); got != "opsmk-datadog-a1b2c3d4e5f60718293a4b5c6d7e8f90-7d" {
		t.Errorf("plain Datadog id: Name = %q", got)
	}
	// Ids that differ only in case, punctuation or past the cut stay apart.
	long := strings.Repeat("x", 60)
	for _, pair := range [][2]string{{"Foo_Bar", "foo-bar"}, {long + "a", long + "b"}} {
		x, y := Name(ir.Asset{Origin: ir.Origin{Vendor: "datadog", ID: pair[0]}}, "7d"), Name(ir.Asset{Origin: ir.Origin{Vendor: "datadog", ID: pair[1]}}, "7d")
		if x == y || len(x) > 63 || len(y) > 63 {
			t.Errorf("%q and %q: names %q and %q", pair[0], pair[1], x, y)
		}
	}
	if got := dnsName(strings.Repeat("x", 70) + "-"); len(got) > 63 || strings.HasSuffix(got, "-") {
		t.Errorf("dnsName too long or trailing dash: %q", got)
	}
}

// Long and non-ASCII titles stay within OpenSLO's 63-character display
// name, keep the window, and stay valid UTF-8 (not !!binary).
func TestLongTitles(t *testing.T) {
	raw := `{"type":"metric","tags":["service:api"],"thresholds":[{"target":99,"timeframe":"7d"},{"target":99,"timeframe":"30d"}]}`
	for _, title := range []string{
		"[payments] checkout API request success rate for EU customers and partners",
		strings.Repeat("日本語のサービス", 20),
		strings.Repeat("a", 116) + "é" + strings.Repeat("b", 10),
	} {
		a := slo(t, "abc", "sum:req.ok{service:api}.as_count()", "sum:req.total{service:api}.as_count()", raw)
		a.Title = title
		res, err := Translate(a, prometheus.Options{})
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for _, f := range res.Files {
			var d doc
			if err := yaml.Unmarshal(f.YAML, &d); err != nil {
				t.Fatal(err)
			}
			dn := d.Metadata.DisplayName
			if n := len([]rune(dn)); n > 63 || !utf8.ValidString(dn) || strings.Contains(string(f.YAML), "!!binary") {
				t.Errorf("display name %q (%d characters)", dn, n)
			}
			if seen[dn] {
				t.Errorf("windows share display name %q", dn)
			}
			seen[dn] = true
		}
		oslo(t, res.Files)
	}
}

// A long id is cut, never the window, so an SLO's windows keep apart.
func TestNameKeepsWindow(t *testing.T) {
	a := ir.Asset{Origin: ir.Origin{Vendor: "datadog", ID: strings.Repeat("f", 80)}}
	n7, n30 := Name(a, "7d"), Name(a, "30d")
	if n7 == n30 || len(n7) > 63 || len(n30) > 63 || !strings.HasSuffix(n7, "-7d") || !strings.HasSuffix(n30, "-30d") {
		t.Errorf("names %q and %q", n7, n30)
	}
}
