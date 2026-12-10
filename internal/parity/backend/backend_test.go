package backend

import (
	"context"
	"net/http"
	"net/http/httptest"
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
