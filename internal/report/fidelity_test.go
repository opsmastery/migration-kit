package report

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
)

var update = flag.Bool("update", false, "rewrite golden files")

var fixedTime = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

// asset builds a synthetic graded monitor.
func asset(id string, g ir.Grade, query string, notes ...ir.Note) ir.Asset {
	return ir.Asset{
		ID:      "datadog-monitor-" + id,
		Kind:    ir.KindMonitor,
		Title:   "Monitor " + id,
		Origin:  ir.Origin{Vendor: "datadog", ID: id},
		Queries: []ir.Query{{Language: "datadog-query", Text: query, Signal: ir.SignalMetrics}},
		Grade:   g,
		Notes:   notes,
	}
}

func note(code, msg string) ir.Note { return ir.Note{Code: code, Message: msg} }

// goldenInput covers every grade, shared note codes, a missing translation,
// an origin URL, an owner, and text that must be escaped in every format.
func goldenInput() Input {
	exact := asset("101", ir.GradeExact, "avg(last_5m):avg:system.load.1{*} > 4")
	exact.Origin.URL = "https://app.example.test/monitors/101"
	exact.Origin.Owner = "team-platform"

	approx := asset("102", ir.GradeApproximate, "avg(last_5m):avg:system.cpu.user{env:prod} by {host} > 80",
		note("METRIC_NAME_UNMAPPED", "system.cpu.user has no mapping; name sanitised to system_cpu_user"),
		note("TIME_AGG_SUBQUERY", "last_5m time aggregation becomes a 5m subquery"))

	approx2 := asset("103", ir.GradeApproximate, "sum(last_10m):sum:http.requests{status:500}.as_count() > 100",
		note("METRIC_NAME_UNMAPPED", "http.requests has no mapping"))

	manual := asset("104", ir.GradeManual, "avg(last_1h):anomalies(avg:disk.used{*}, 'basic', 2) >= 1",
		note("UNSUPPORTED_FUNCTION", "anomalies() has no PromQL equivalent"))
	manual.Title = `Disk <script>alert("x")</script> | anomalies`

	retire := asset("105", ir.GradeRetire, "avg(last_5m):avg:old.metric{*} > 1",
		note("UNUSED_90D", "no views or firings in 90 days"))

	return Input{
		Vendor:      "datadog",
		Target:      "prometheus-rules",
		GeneratedAt: fixedTime,
		ToolVersion: "v0.0.0-test",
		Assets:      []ir.Asset{retire, exact, approx2, manual, approx},
		Translations: map[string]string{
			"datadog-monitor-101": "avg(system_cpu_load_average_1m) > 4",
			"datadog-monitor-102": "avg_over_time((avg by (host) (system_cpu_user{env=\"prod\"}))[5m:1m]) > 80",
			"datadog-monitor-103": "sum(increase(http_requests{status=\"500\"}[10m])) > 100",
		},
	}
}

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", "golden", name)
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test -update to create it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from golden (run go test -update after checking the diff)\n got:\n%s", path, got)
	}
}

func TestGolden(t *testing.T) {
	f, err := Build(goldenInput())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		write func(*bytes.Buffer) error
	}{
		{"fidelity.json", func(b *bytes.Buffer) error { return f.WriteJSON(b) }},
		{"fidelity.html", func(b *bytes.Buffer) error { return f.WriteHTML(b) }},
		{"fidelity.md", func(b *bytes.Buffer) error { return f.WriteMarkdown(b) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b bytes.Buffer
			if err := tc.write(&b); err != nil {
				t.Fatal(err)
			}
			golden(t, tc.name, b.Bytes())
		})
	}
}

func TestBuildIsDeterministic(t *testing.T) {
	in := goldenInput()
	first, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	// Reverse the input order; the report must not change.
	for i, j := 0, len(in.Assets)-1; i < j; i, j = i+1, j-1 {
		in.Assets[i], in.Assets[j] = in.Assets[j], in.Assets[i]
	}
	second, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Error("report depends on input order")
	}
}

func TestCoverageAndOrder(t *testing.T) {
	f, err := Build(goldenInput())
	if err != nil {
		t.Fatal(err)
	}
	want := Coverage{Total: 5, Exact: 1, Approximate: 2, Manual: 1, Retire: 1, AutoShare: 0.75}
	if f.Coverage != want {
		t.Errorf("coverage = %+v, want %+v", f.Coverage, want)
	}
	var order []string
	for _, r := range f.Rows {
		order = append(order, r.ID)
	}
	wantOrder := []string{"datadog-monitor-104", "datadog-monitor-102", "datadog-monitor-103", "datadog-monitor-101", "datadog-monitor-105"}
	if !reflect.DeepEqual(order, wantOrder) {
		t.Errorf("row order = %v, want %v", order, wantOrder)
	}
	wantCodes := []CodeStat{
		{"METRIC_NAME_UNMAPPED", 2},
		{"TIME_AGG_SUBQUERY", 1},
		{"UNSUPPORTED_FUNCTION", 1},
		{"UNUSED_90D", 1},
	}
	if !reflect.DeepEqual(f.NoteCodes, wantCodes) {
		t.Errorf("note codes = %v, want %v", f.NoteCodes, wantCodes)
	}
}

// A code repeated within one asset counts that asset once.
func TestNoteCodeCountedOncePerAsset(t *testing.T) {
	a := asset("1", ir.GradeApproximate, "q", note("X", "first"), note("X", "second"))
	f, err := Build(Input{Vendor: "datadog", Assets: []ir.Asset{a}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []CodeStat{{"X", 1}}; !reflect.DeepEqual(f.NoteCodes, want) {
		t.Errorf("got %v, want %v", f.NoteCodes, want)
	}
	if len(f.Rows[0].Notes) != 2 {
		t.Errorf("row lost a note: %v", f.Rows[0].Notes)
	}
}

func TestBuildRejects(t *testing.T) {
	ok := asset("1", ir.GradeExact, "q")
	cases := []struct {
		name string
		in   Input
		want []string // every substring must appear in the error
	}{
		{"no vendor", Input{Assets: []ir.Asset{ok}}, []string{"vendor is required"}},
		{"ungraded", Input{Vendor: "datadog", Assets: []ir.Asset{asset("2", "", "q")}},
			[]string{"datadog-monitor-2: not graded"}},
		{"silent approximate", Input{Vendor: "datadog", Assets: []ir.Asset{asset("3", ir.GradeApproximate, "q")}},
			[]string{"datadog-monitor-3", "needs a note"}},
		{"duplicate id", Input{Vendor: "datadog", Assets: []ir.Asset{ok, ok}},
			[]string{"duplicate asset id datadog-monitor-1"}},
		{"orphan translation", Input{Vendor: "datadog", Assets: []ir.Asset{ok}, Translations: map[string]string{"nope": "up"}},
			[]string{"translation for unknown asset nope"}},
		{"all problems reported", Input{Vendor: "datadog", Assets: []ir.Asset{asset("2", "", "q"), asset("3", ir.GradeManual, "q")}},
			[]string{"2 problem(s)", "datadog-monitor-2", "datadog-monitor-3"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Build(tc.in)
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not mention %q", err, w)
				}
			}
		})
	}
}

func TestEmptyEstate(t *testing.T) {
	f, err := Build(Input{Vendor: "datadog", GeneratedAt: fixedTime})
	if err != nil {
		t.Fatal(err)
	}
	var j, h, m bytes.Buffer
	if err := f.WriteJSON(&j); err != nil {
		t.Fatal(err)
	}
	if err := f.WriteHTML(&h); err != nil {
		t.Fatal(err)
	}
	if err := f.WriteMarkdown(&m); err != nil {
		t.Fatal(err)
	}
	// Empty lists are written as [], not null, so consumers need no special case.
	if !strings.Contains(j.String(), `"rows": []`) || !strings.Contains(j.String(), `"noteCodes": []`) {
		t.Errorf("empty report JSON should use []:\n%s", j.String())
	}
}

func TestJSONRoundTrip(t *testing.T) {
	f, err := Build(goldenInput())
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := f.WriteJSON(&b); err != nil {
		t.Fatal(err)
	}
	got, err := ReadJSON(bytes.NewReader(b.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, f) {
		t.Errorf("round trip changed the report:\n got %+v\nwant %+v", got, f)
	}
}

func TestReadJSONRejects(t *testing.T) {
	for name, in := range map[string]string{
		"unknown field":  `{"schemaVersion":"` + SchemaVersion + `","surprise":1}`,
		"wrong version":  `{"schemaVersion":"opsmk.dev/report/fidelity/v0"}`,
		"not json":       `<html>`,
		"missing schema": `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ReadJSON(strings.NewReader(in)); err == nil {
				t.Error("expected an error")
			}
		})
	}
}

// The HTML must work offline and must not let asset text inject markup.
func TestHTMLSafety(t *testing.T) {
	in := goldenInput()
	in.Assets[0].Origin.URL = "javascript:alert(1)"
	f, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := f.WriteHTML(&b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, banned := range []string{"<script", "javascript:", "src=", "@import", "http://"} {
		if strings.Contains(strings.ToLower(out), banned) {
			t.Errorf("HTML contains %q", banned)
		}
	}
	if !strings.Contains(out, "&lt;script&gt;") {
		t.Error("asset title was not escaped")
	}
}

func TestMarkdownSafety(t *testing.T) {
	f, err := Build(goldenInput())
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := f.WriteMarkdown(&b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if strings.Contains(out, "<script") {
		t.Error("markdown contains raw markup from an asset title")
	}
	if !strings.Contains(out, `\| anomalies`) {
		t.Error("pipe in a title was not escaped")
	}
	// Exact and retired assets are counted, not listed.
	if strings.Contains(out, "datadog-monitor-101") || strings.Contains(out, "datadog-monitor-105") {
		t.Error("markdown lists an exact or retired asset")
	}
}

// On a large estate the summary stays under GitHub's PR-description limit
// and says how many rows were left out.
func TestMarkdownCapsLargeEstates(t *testing.T) {
	var assets []ir.Asset
	for i := 0; i < 2000; i++ {
		g := ir.GradeApproximate
		if i%3 == 0 {
			g = ir.GradeManual
		}
		assets = append(assets, asset(fmt.Sprintf("%04d", i), g, "avg(last_5m):avg:a{*} > 1",
			note("METRIC_NAME_UNMAPPED", strings.Repeat("long explanation ", 8))))
	}
	f, err := Build(Input{Vendor: "datadog", GeneratedAt: fixedTime, Assets: assets})
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := f.WriteMarkdown(&b); err != nil {
		t.Fatal(err)
	}
	if n := len([]rune(b.String())); n > 65536 {
		t.Errorf("markdown is %d characters, over GitHub's 65,536 limit", n)
	}
	for _, want := range []string{"Needs a human (manual): 667", "…and 567 more", "Check the notes (approximate): 1333", "…and 1283 more"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("markdown lacks %q", want)
		}
	}
}

// Long titles, many long notes and many note codes stay within the limit:
// the row caps alone would not bound them.
func TestMarkdownBudgetWorstCase(t *testing.T) {
	var assets []ir.Asset
	for i := 0; i < 3000; i++ {
		g := ir.GradeApproximate
		if i%2 == 0 {
			g = ir.GradeManual
		}
		var notes []ir.Note
		for j := 0; j < 20; j++ {
			notes = append(notes, note(fmt.Sprintf("CODE_%03d_%s", (i+j)%200, strings.Repeat("X", 80)), strings.Repeat("a very long explanation <b>|</b> ", 60)))
		}
		a := asset(fmt.Sprintf("%04d", i), g, "avg(last_5m):avg:a{*} > 1", notes...)
		a.Title = strings.Repeat("Ünïcödé title ", 40)
		assets = append(assets, a)
	}
	f, err := Build(Input{Vendor: "datadog", GeneratedAt: fixedTime, Assets: assets})
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := f.WriteMarkdown(&b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if n := len([]rune(out)); n > 65536 {
		t.Errorf("markdown is %d characters, over GitHub's 65,536 limit", n)
	}
	for _, want := range []string{"more note codes", "Needs a human (manual): 1500", "Check the notes (approximate): 1500", "see the HTML or JSON report for every asset", "<sub>Generated by opsmk"} {
		if !strings.Contains(out, want) {
			t.Errorf("markdown lacks %q", want)
		}
	}
	if !strings.HasSuffix(out, "</sub>\n") {
		t.Error("the footer is not last")
	}
}

// A title cannot ping people or form a link when the summary is posted,
// and the vendor in the heading is escaped too.
func TestMarkdownMentionsAndLinks(t *testing.T) {
	in := goldenInput()
	for i := range in.Assets {
		if in.Assets[i].Grade == "manual" || in.Assets[i].Grade == "approximate" {
			in.Assets[i].Title = `Ping @acme/oncall, [click](https://example.invalid), \[again\](http://x.invalid) and www.example.invalid`
			break
		}
	}
	in.Vendor = "datadog <b>@everyone</b>"
	f, err := Build(in)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := f.WriteMarkdown(&b); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, banned := range []string{"@acme", "@everyone", "[click](", "<b>", "https://example", "http://x", "www.example", `\\[again\\]`} {
		if strings.Contains(out, banned) {
			t.Errorf("markdown contains %q", banned)
		}
	}
	if !strings.Contains(out, `\[click\]`) || !strings.Contains(out, "@\u200bacme/oncall") {
		t.Errorf("title not escaped as expected:\n%s", out)
	}
}
