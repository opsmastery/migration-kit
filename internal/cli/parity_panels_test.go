package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/parity/backend"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

func fakeBackends(t *testing.T, t0 time.Time, promValue float64) (dd, prom *httptest.Server) {
	t.Helper()
	dd = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var pts [][]float64
		for m := range 60 {
			pts = append(pts, []float64{float64(t0.Add(time.Duration(m) * time.Minute).UnixMilli()), 10})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "series": []any{map[string]any{"pointlist": pts, "tag_set": []string{}}}})
	}))
	prom = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var vals [][]any
		for m := range 60 {
			vals = append(vals, []any{float64(t0.Add(time.Duration(m) * time.Minute).Unix()), strconv.FormatFloat(promValue, 'g', -1, 64)})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": []any{map[string]any{"metric": map[string]string{}, "values": vals}}}})
	}))
	t.Cleanup(dd.Close)
	t.Cleanup(prom.Close)
	return dd, prom
}

func TestParityPanels(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	snap := filepath.Join("..", "..", "testdata", "datadog", "dashboards-snapshot.json")
	env := map[string]string{"DATADOG_API_KEY": "k", "DATADOG_APP_KEY": "a"}
	run := func(promValue float64) (string, error) {
		dd, prom := fakeBackends(t, t0, promValue)
		old := datadogBaseOverride
		datadogBaseOverride = dd.URL
		defer func() { datadogBaseOverride = old }()
		f := panelsFlags{open: prom.URL, from: t0.Format(time.RFC3339), to: t0.Add(time.Hour).Format(time.RFC3339), only: []string{"syn-000"}}
		f.input, f.strategy, f.step = snap, "UnderscoreEscapingWithSuffixes", time.Minute
		var out strings.Builder
		err := panelsRun(t.Context(), f, &out, func(k string) string { return env[k] }, time.Now)
		return out.String(), err
	}
	out, err := run(10.2)
	if err != nil {
		t.Fatal(err, out)
	}
	// Matching series pass; the error-ratio formula over widened counter
	// reads cannot be averaged like for like, so it is unproven, not failed.
	if !strings.Contains(out, " 0 fail, 1 unproven of ") || !strings.Contains(out, "error ratio [f1]") || !strings.Contains(out, "cannot be compared point by point") {
		t.Errorf("matching series should pass, the ratio be unproven:\n%s", out)
	}
	out, err = run(20)
	if err == nil || !strings.Contains(out, "fail") {
		t.Errorf("a 50%% difference should fail: %v\n%s", err, out)
	}
}

func TestSubstitute(t *testing.T) {
	d := map[string]string{"env": "prod", "host": "*"}
	if got := substituteDatadog(`avg:cpu{env:$env,host:$host} by {host}`, d); got != `avg:cpu{env:prod} by {host}` {
		t.Errorf("datadog: %s", got)
	}
	if got := substituteDatadog(`avg:cpu{host:$host}`, d); got != `avg:cpu{*}` {
		t.Errorf("datadog all dropped: %s", got)
	}
	if got := substitutePromQL(`cpu{env=~"$env",host=~"$host"}`, d); got != `cpu{env=~"prod",host=~".*"}` {
		t.Errorf("promql: %s", got)
	}
}

// A default with regex metacharacters is escaped for the regex and for the
// quoted PromQL string, so the query parses and matches the literal value.
func TestSubstitutePromQLEscapes(t *testing.T) {
	got := substitutePromQL(`up{host=~"$host"}`, map[string]string{"host": "api.example.com"})
	if want := `up{host=~"api\\.example\\.com"}`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	e, err := prometheus.ParsePromQL(got)
	if err != nil {
		t.Fatalf("does not parse: %v", err)
	}
	if !strings.Contains(e.String(), `api\\.example\\.com`) {
		t.Errorf("parsed as %s", e)
	}
}

func TestPromLabelNames(t *testing.T) {
	got, err := promLabelNames([]backend.Series{{Labels: map[string]string{"k8s-pod": "p1", "host": "a"}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Key() != `{host="a",k8s_pod="p1"}` {
		t.Errorf("got %s", got[0].Key())
	}
	// A mapping pack's rename wins over plain sanitising.
	got, err = promLabelNames([]backend.Series{{Labels: map[string]string{"k8s-pod": "p1", "host": "a"}}}, map[string]string{"host": "host_name"})
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Key() != `{host_name="a",k8s_pod="p1"}` {
		t.Errorf("with renames: got %s", got[0].Key())
	}
}

// Two tags that become the same label with different values are an error,
// the same one on every run (Go map order is random); equal values are not.
func TestPromLabelNamesCollision(t *testing.T) {
	in := []backend.Series{{Labels: map[string]string{"k8s-pod": "p1", "k8s_pod": "p2"}}}
	for i := 0; i < 50; i++ {
		_, err := promLabelNames(in, nil)
		if err == nil {
			t.Fatal("want an error for k8s-pod and k8s_pod with different values")
		}
		if !strings.Contains(err.Error(), `"k8s-pod" and "k8s_pod"`) || !strings.Contains(err.Error(), `"k8s_pod"`) {
			t.Fatalf("error not deterministic or unclear: %v", err)
		}
	}
	same := []backend.Series{{Labels: map[string]string{"k8s-pod": "p1", "k8s_pod": "p1"}}}
	got, err := promLabelNames(same, nil)
	if err != nil || got[0].Key() != `{k8s_pod="p1"}` {
		t.Errorf("equal values: got %v, %v", got, err)
	}
}

// Targets with a widened counter read average the Datadog side over the
// same range, fetching the steps before the window that it needs.
func TestParityPanelsSmoothsWidenedReads(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var earliest int64
	pinned := false
	dd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		pinned = pinned || strings.HasSuffix(q, ".rollup(sum, 60)") || strings.HasSuffix(q, ".rollup(avg, 60)")
		from, _ := strconv.ParseInt(r.URL.Query().Get("from"), 10, 64)
		if earliest == 0 || from < earliest {
			earliest = from
		}
		var pts [][]float64
		for m := -10; m < 60; m++ {
			pts = append(pts, []float64{float64(t0.Add(time.Duration(m) * time.Minute).UnixMilli()), 10})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "series": []any{map[string]any{"pointlist": pts, "tag_set": []string{}}}})
	}))
	defer dd.Close()
	_, prom := fakeBackends(t, t0, 10)
	old := datadogBaseOverride
	datadogBaseOverride = dd.URL
	defer func() { datadogBaseOverride = old }()
	report := filepath.Join(t.TempDir(), "panels.json")
	f := panelsFlags{open: prom.URL, from: t0.Format(time.RFC3339), to: t0.Add(time.Hour).Format(time.RFC3339), only: []string{"syn-000"}, jsonOut: report}
	f.input, f.strategy, f.step, f.sampleIntv = filepath.Join("..", "..", "testdata", "datadog", "dashboards-snapshot.json"), "UnderscoreEscapingWithSuffixes", time.Minute, time.Minute
	var out strings.Builder
	if err := panelsRun(t.Context(), f, &out, func(k string) string { return map[string]string{"DATADOG_API_KEY": "k", "DATADOG_APP_KEY": "a"}[k] }, time.Now); err != nil {
		t.Fatal(err, out.String())
	}
	if earliest != t0.Add(-3*time.Minute).Unix() {
		t.Errorf("earliest Datadog from = %s, want 3 steps before the window", time.Unix(earliest, 0).UTC())
	}
	data, err := os.ReadFile(report)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"datadogSmoothedOver": "4m0s"`) {
		t.Errorf("no smoothed target in the report")
	}
	if !pinned {
		t.Error("no Datadog query pinned to the step with .rollup(sum|avg, 60)")
	}

	// A step that does not divide the range: unproven, with the reason.
	f.step, f.jsonOut = 90*time.Second, ""
	out.Reset()
	_ = panelsRun(t.Context(), f, &out, func(k string) string { return map[string]string{"DATADOG_API_KEY": "k", "DATADOG_APP_KEY": "a"}[k] }, time.Now)
	if !strings.Contains(out.String(), "not a whole number of 1m30s steps") {
		t.Errorf("uneven step:\n%s", out.String())
	}
}

func TestSmoothPlan(t *testing.T) {
	widened := prometheus.PanelTarget{Ref: "a", Legend: "a", Range: 4 * time.Minute, RangeRollup: "sum", Widened: true}
	plain := ir.Panel{}
	formula := ir.Panel{Formulas: []string{"a"}}
	for _, c := range []struct {
		name, query string
		panel       ir.Panel
		target      prometheus.PanelTarget
		step        time.Duration
		k           int
		datadog     string
		why         string
	}{
		{"plain", "sum:hits{*}.as_count()", plain, widened, time.Minute, 4, "sum:hits{*}.as_count().rollup(sum, 60)", ""},
		{"bare formula", "(sum:hits{*}.as_count())", formula, widened, time.Minute, 4, "sum:hits{*}.as_count().rollup(sum, 60)", ""},
		{"own rollup at the step", "sum:hits{*}.as_count().rollup(sum, 60)", plain, widened, time.Minute, 4, "sum:hits{*}.as_count().rollup(sum, 60)", ""},
		{"own rollup, other interval", "sum:hits{*}.as_count().rollup(sum, 120)", plain, widened, time.Minute, 1, "", "own rollup interval"},
		{"ratio formula", "(a) / (b)", ir.Panel{Formulas: []string{"a / b"}}, prometheus.PanelTarget{Legend: "a / b", Widened: true}, time.Minute, 1, "", "not a single counter read"},
		{"formula over one query", "(sum:hits{*}.as_count()) * 2", ir.Panel{Formulas: []string{"a * 2"}}, prometheus.PanelTarget{Legend: "a * 2", Range: 4 * time.Minute, RangeRollup: "avg", Widened: true}, time.Minute, 1, "", "comes from a formula"},
		{"uneven step", "sum:hits{*}.as_count()", plain, widened, 90 * time.Second, 1, "", "not a whole number"},
	} {
		pr := PanelReport{Datadog: c.query}
		k, why := smoothPlan(&pr, c.panel, c.target, c.step)
		if k != c.k || (c.why == "" && why != "") || !strings.Contains(why, c.why) || (c.datadog != "" && pr.Datadog != c.datadog) {
			t.Errorf("%s: k=%d why=%q datadog=%q", c.name, k, why, pr.Datadog)
		}
	}
}
