package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testRules = `groups:
  - name: t
    rules:
      - alert: load_high_1
        expr: avg_over_time((avg by (host) (system_load_1{env="prod"}))[5m:1m]) > 4
        labels: {severity: critical, opsmk_source: datadog, opsmk_source_id: "1"}
        annotations: {summary: load high}
      - alert: weekly_2
        expr: avg_over_time(x[5m] offset 1w) > 1
        labels: {severity: critical, opsmk_source: datadog, opsmk_source_id: "2"}
`

func TestParityAlertsTestsOffline(t *testing.T) {
	dir := t.TempDir()
	rules := filepath.Join(dir, "rules.yaml")
	if err := os.WriteFile(rules, []byte(testRules), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runCLI(t, "parity", "alerts", "--rules", rules, "--tests", filepath.Join(dir, "tests"))
	if err != nil {
		t.Fatal(err, out)
	}
	for _, s := range []string{"tests for 1 of 2 unproven alerts", "no test for weekly_2"} {
		if !strings.Contains(out, s) {
			t.Errorf("output lacks %q:\n%s", s, out)
		}
	}
	data, err := os.ReadFile(filepath.Join(dir, "tests", "unproven-alerts.test.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "../rules.yaml") || !strings.Contains(string(data), "load_high_1") {
		t.Errorf("test file:\n%s", data)
	}
	if _, err := runCLI(t, "parity", "alerts", "--rules", rules); err == nil {
		t.Error("no --open and no --tests should fail")
	}
}

// Old and new sides fire at the same minute: pass. The monitor with no
// events and a rule that never fires: unproven.
func TestParityAlertsCompare(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	fireAt := t0.Add(30 * time.Minute)
	dd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("filter[query]")
		var data []any
		if strings.Contains(q, "@monitor.id:1") {
			for _, e := range []struct {
				at     time.Time
				status string
			}{{fireAt, "error"}, {fireAt.Add(10 * time.Minute), "ok"}} {
				data = append(data, map[string]any{"attributes": map[string]any{
					"timestamp":  e.at.Format(time.RFC3339),
					"attributes": map[string]any{"status": e.status, "monitor_id": 1},
				}})
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer dd.Close()
	prom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var result []any
		if strings.Contains(r.FormValue("query"), "system_load_1") {
			var vals [][]any
			for m := 30; m < 40; m++ {
				vals = append(vals, []any{float64(t0.Add(time.Duration(m) * time.Minute).Unix()), "5"})
			}
			result = append(result, map[string]any{"metric": map[string]string{"host": "a"}, "values": vals})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": result}})
	}))
	defer prom.Close()

	dir := t.TempDir()
	rules := filepath.Join(dir, "rules.yaml")
	if err := os.WriteFile(rules, []byte(testRules), 0o644); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"DATADOG_API_KEY": "k", "DATADOG_APP_KEY": "a"}
	var out strings.Builder
	f := alertsFlags{rules: rules, open: prom.URL, from: t0.Format(time.RFC3339), to: t0.Add(2 * time.Hour).Format(time.RFC3339), step: time.Minute, jsonOut: filepath.Join(dir, "a.json"), htmlOut: filepath.Join(dir, "out", "a.html")}
	t.Setenv("SOURCE_DATE_EPOCH", "1796083200")
	err := alertsRunWith(t, f, &out, env, dd.URL)
	if err != nil {
		t.Fatal(err, out.String())
	}
	page, err := os.ReadFile(f.htmlOut)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Alert parity report: ", "<code>load_high_1</code>", "<th>Old</th>", "Window 2026-12-01T00:00:00Z to 2026-12-01T02:00:00Z"} {
		if !strings.Contains(string(page), want) {
			t.Errorf("html lacks %q", want)
		}
	}
	if !strings.Contains(out.String(), "1 pass, 0 fail, 1 unproven of 2 rules") {
		t.Errorf("output:\n%s", out.String())
	}
}

func alertsRunWith(t *testing.T, f alertsFlags, out *strings.Builder, env map[string]string, ddURL string) error {
	t.Helper()
	old := datadogBaseOverride
	datadogBaseOverride = ddURL
	defer func() { datadogBaseOverride = old }()
	return alertsRun(t.Context(), f, out, func(k string) string { return env[k] }, time.Now)
}
