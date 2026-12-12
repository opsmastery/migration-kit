package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// --vendor datadog counts an earlier canary run on Datadog, through
// --api-url and --ca-file, and leaves the top-N check unproven.
func TestIngestVendorDatadog(t *testing.T) {
	end := time.Now().Add(-2 * time.Minute).Truncate(time.Minute)
	var ddQueries []string
	dd := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("DD-API-KEY") != "k" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		ddQueries = append(ddQueries, r.URL.Query().Get("query"))
		// 60 samples a minute for the ten minutes before end.
		var pts []string
		for m := 10; m >= 1; m-- {
			pts = append(pts, fmt.Sprintf("[%d,60]", end.Add(-time.Duration(m)*time.Minute).UnixMilli()))
		}
		_, _ = fmt.Fprintf(w, `{"status":"ok","series":[{"metric":"opsmk_canary","pointlist":[%s]}]}`, strings.Join(pts, ","))
	}))
	defer dd.Close()
	prom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var result []any
		if strings.Contains(r.FormValue("query"), "opsmk_canary") {
			result = append(result, map[string]any{"metric": map[string]string{}, "values": [][]any{{float64(end.Unix()), "570"}}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": result}})
	}))
	defer prom.Close()
	t.Setenv("DATADOG_API_KEY", "k")
	t.Setenv("DATADOG_APP_KEY", "a")
	t.Setenv("DD_SITE", "")
	f := ingestFlags{conn: ddConn{apiURL: dd.URL, caFile: writeCA(t, dd)}, open: prom.URL, vendor: "datadog",
		run: "r1", window: 10 * time.Minute, settle: 2 * time.Minute, interval: 10 * time.Second, series: 1}
	var out strings.Builder
	err := ingestRun(t.Context(), f, &out, func() time.Time { return end.Add(2 * time.Minute) })
	// The open side holds 570 of the 600 samples on Datadog: 95%, a fail.
	if err == nil || !strings.Contains(out.String(), "open holds 570 of 600") {
		t.Errorf("err %v, output:\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "not available on Datadog") {
		t.Errorf("top-N not unproven:\n%s", out.String())
	}
	if len(ddQueries) == 0 || ddQueries[0] != "sum:opsmk_canary{run:r1}.rollup(count, 60)" {
		t.Errorf("Datadog queries %q", ddQueries)
	}
}
