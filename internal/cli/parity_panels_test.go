package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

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
	if !strings.Contains(out, " 0 fail, 0 unproven of ") {
		t.Errorf("matching series should all pass:\n%s", out)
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
	got := promLabelNames([]backend.Series{{Labels: map[string]string{"k8s-pod": "p1", "host": "a"}}}, nil)
	if got[0].Key() != `{host="a",k8s_pod="p1"}` {
		t.Errorf("got %s", got[0].Key())
	}
	// A mapping pack's rename wins over plain sanitising.
	got = promLabelNames([]backend.Series{{Labels: map[string]string{"k8s-pod": "p1", "host": "a"}}}, map[string]string{"host": "host_name"})
	if got[0].Key() != `{host_name="a",k8s_pod="p1"}` {
		t.Errorf("with renames: got %s", got[0].Key())
	}
}
