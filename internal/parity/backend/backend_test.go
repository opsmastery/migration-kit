package backend

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

var t0 = time.Unix(1765274400, 0).UTC() // the epoch values below are relative to this

func TestPrometheusQueryRange(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/api/v1/query_range" || q.Get("step") != "60" || q.Get("start") != "1765274400" {
			t.Errorf("request %s", r.URL)
		}
		if q.Get("query") == "bad(" {
			_, _ = w.Write([]byte(`{"status":"error","errorType":"bad_data","error":"parse error"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[
			{"metric":{"__name__":"up","job":"a"},"values":[[1765274400,"1"],[1765274460.5,"0.5"]]}]}}`))
	}))
	defer srv.Close()
	p := &Prometheus{URL: srv.URL}
	got, err := p.QueryRange(context.Background(), "up", t0, t0.Add(time.Hour), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].Points) != 2 || got[0].Points[1].V != 0.5 || !got[0].Points[1].T.Equal(t0.Add(60500*time.Millisecond)) {
		t.Fatalf("%+v", got)
	}
	if got[0].Key() != `{__name__="up",job="a"}` {
		t.Errorf("key %s", got[0].Key())
	}
	if _, err := p.QueryRange(context.Background(), "bad(", t0, t0.Add(time.Hour), time.Minute); err == nil || !strings.Contains(err.Error(), "parse error") {
		t.Errorf("err = %v", err)
	}
}

func TestDatadogQueryRange(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Header.Get("DD-API-KEY") != "k" || q.Get("from") != "1765274400" || q.Get("to") != "1765278000" {
			t.Errorf("request %s", r.URL)
		}
		_, _ = w.Write([]byte(`{"status":"ok","series":[
			{"metric":"system.load.1","scope":"host:a,env:prod","tag_set":["host:a","env:prod"],"pointlist":[[1765274400000,1.5],[1765274460000,null],[1765274520000,2]]},
			{"metric":"system.load.1","scope":"host:b","pointlist":[[1765274400000,3]]}]}`))
	}))
	defer srv.Close()
	d := &Datadog{BaseURL: srv.URL, APIKey: "k", AppKey: "a"}
	got, err := d.QueryRange(context.Background(), "avg:system.load.1{*} by {host}", t0, t0.Add(time.Hour), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || len(got[0].Points) != 2 || got[0].Labels["host"] != "a" || got[1].Labels["host"] != "b" {
		t.Fatalf("%+v", got)
	}
	if !got[0].Points[1].T.Equal(t0.Add(2 * time.Minute)) {
		t.Errorf("ms timestamps: %v", got[0].Points[1].T)
	}
}

func TestDatadogMonitorEvents(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		q := r.URL.Query()
		if r.URL.Path != "/api/v2/events" || q.Get("filter[query]") != "@monitor.id:42" || q.Get("filter[from]") != "1765274400000" {
			t.Errorf("request %s", r.URL)
		}
		if q.Get("page[cursor]") == "" {
			_, _ = w.Write([]byte(`{"data":[
				{"attributes":{"timestamp":1765274700000,"attributes":{"status":"error","monitor_id":42}}},
				{"attributes":{"timestamp":"2025-12-09T10:03:20Z","attributes":{"status":"error","monitor_id":7}}}],
				"meta":{"page":{"after":"next"}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"attributes":{"timestamp":1765275000000,"status":"ok","monitor_id":42}}],"meta":{"page":{}}}`))
	}))
	defer srv.Close()
	d := &Datadog{BaseURL: srv.URL}
	got, err := d.MonitorEvents(context.Background(), 42, t0, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || len(got) != 2 || got[0].Status != "error" || got[1].Status != "ok" || !got[1].T.Equal(t0.Add(10*time.Minute)) {
		t.Fatalf("calls %d, events %+v", calls, got)
	}
}

// The shape the live v2 events API returned (2026-12-10) for a simple
// monitor that fired and recovered: an RFC 3339 timestamp at the top, the
// status and monitor id nested, and the group "*".
func TestDatadogMonitorEventsLiveShape(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[
			{"attributes":{"timestamp":"2025-12-09T10:05:00Z","message":"x","tags":["env:lab"],"attributes":{"status":"error","monitor_id":42,"title":"[Triggered] probe","monitor":{"groups":["*"]}}}},
			{"attributes":{"timestamp":"2025-12-09T10:12:00Z","message":"x","tags":["env:lab"],"attributes":{"status":"ok","monitor_id":42,"title":"[Recovered] probe","monitor":{"groups":["*"]}}}}],
			"meta":{"page":{}}}`))
	}))
	defer srv.Close()
	got, err := (&Datadog{BaseURL: srv.URL}).MonitorEvents(context.Background(), 42, t0, t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Status != "error" || got[1].Status != "ok" || got[0].Group != "*" || !got[0].T.Equal(t0.Add(5*time.Minute)) {
		t.Fatalf("events %+v", got)
	}
}

// A 14-day range at a 1-minute step (20,161 points) is split into requests
// within Prometheus's per-query limit, on one step grid, without gaps or
// repeated points.
func TestPrometheusQueryRangeChunks(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		from, _ := strconv.ParseInt(r.URL.Query().Get("start"), 10, 64)
		to, _ := strconv.ParseInt(r.URL.Query().Get("end"), 10, 64)
		if n := (to-from)/60 + 1; n > 11000 {
			http.Error(w, "exceeded maximum resolution of 11,000 points per timeseries", http.StatusBadRequest)
			return
		}
		var vals []string
		for ts := from; ts <= to; ts += 60 {
			vals = append(vals, fmt.Sprintf(`[%d,"1"]`, ts))
		}
		_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"job":"x"},"values":[%s]}]}}`, strings.Join(vals, ","))
	}))
	defer srv.Close()
	start := time.Unix(1_700_000_000, 0).UTC().Truncate(time.Minute)
	end := start.Add(14 * 24 * time.Hour)
	ss, err := (&Prometheus{URL: srv.URL}).QueryRange(context.Background(), "up", start, end, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if requests != 3 || len(ss) != 1 {
		t.Fatalf("%d requests, %d series", requests, len(ss))
	}
	pts := ss[0].Points
	if len(pts) != 20161 {
		t.Fatalf("%d points, want 20161", len(pts))
	}
	for i := 1; i < len(pts); i++ {
		if pts[i].T.Sub(pts[i-1].T) != time.Minute {
			t.Fatalf("gap or repeat at %d: %s then %s", i, pts[i-1].T, pts[i].T)
		}
	}
	if !pts[0].T.Equal(start) || !pts[len(pts)-1].T.Equal(end) {
		t.Errorf("covers %s..%s", pts[0].T, pts[len(pts)-1].T)
	}
}

// The Prometheus client follows a same-host redirect (a proxy) but refuses
// one to another host, which would receive its headers.
func TestPrometheusRedirects(t *testing.T) {
	got := ""
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-Scope-OrgID")
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved/api/v1/query_range" {
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[]}}`))
			return
		}
		if r.URL.Query().Get("away") != "" {
			http.Redirect(w, r, other.URL+"/api/v1/query_range", http.StatusFound)
			return
		}
		http.Redirect(w, r, "/moved"+r.URL.Path+"?"+r.URL.RawQuery, http.StatusFound)
	}))
	defer srv.Close()
	hdr := http.Header{"X-Scope-OrgID": {"tenant-secret"}} // Go forwards custom headers, unlike Authorization
	p := &Prometheus{URL: srv.URL, Header: hdr}
	if _, err := p.QueryRange(context.Background(), "up", t0, t0.Add(time.Minute), time.Minute); err != nil {
		t.Errorf("same-host redirect: %v", err)
	}
	p = &Prometheus{URL: srv.URL + "/?away=1&", Header: hdr}
	_, _ = p.QueryRange(context.Background(), "up", t0, t0.Add(time.Minute), time.Minute)
	if got != "" {
		t.Error("headers followed a redirect to another host")
	}
}

func TestSameHostRefusesSchemeChange(t *testing.T) {
	from, _ := http.NewRequest(http.MethodGet, "https://prom.example/api", nil)
	to, _ := http.NewRequest(http.MethodGet, "http://prom.example/api", nil)
	if sameHost(to, []*http.Request{from}) == nil {
		t.Error("followed https to http")
	}
	if err := sameHost(from, []*http.Request{to}); err != nil {
		t.Errorf("http to https on the same host refused: %v", err)
	}
}

// The canary count sums the per-minute counts of every series inside the
// window and asks Datadog for the run's canary only.
func TestDatadogCanaryCount(t *testing.T) {
	start := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	var query string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.Query().Get("query")
		ms := func(m int) int64 { return start.Add(time.Duration(m) * time.Minute).UnixMilli() }
		_, _ = fmt.Fprintf(w, `{"status":"ok","series":[
			{"metric":"opsmk_canary","tag_set":["series:0"],"pointlist":[[%d,6],[%d,6],[%d,6]]},
			{"metric":"opsmk_canary","tag_set":["series:1"],"pointlist":[[%d,6],[%d,null],[%d,99]]}]}`,
			ms(0), ms(1), ms(-1), ms(0), ms(1), ms(10))
	}))
	defer srv.Close()
	d := &Datadog{BaseURL: srv.URL, APIKey: "k", AppKey: "a"}
	n, err := d.CanaryCount(context.Background(), "r1", start, start.Add(10*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	// Inside [start, end): 6+6 for series 0, 6 for series 1. The minute
	// before the window and the one at its end do not count.
	if n != 18 {
		t.Errorf("count = %v, want 18", n)
	}
	if query != "sum:opsmk_canary{run:r1}.rollup(count, 60)" {
		t.Errorf("query = %q", query)
	}
}
