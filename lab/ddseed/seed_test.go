package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/opsmastery/migration-kit/internal/synth"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var estateDir = filepath.Join("..", "..", "testdata", "datadog", "estate")

// fakeDatadog is an in-memory Datadog API that enforces what the real one
// does for the seeder: references must exist on create, and an asset that
// another still uses cannot be deleted.
type fakeDatadog struct {
	t          *testing.T
	mu         sync.Mutex
	nextID     int64
	monitors   map[string]map[string]any
	slos       map[string]map[string]any
	dashboards map[string]map[string]any
	reject     map[string]bool // monitor types the fake refuses, like an account without the feature
	limited    int             // respond 429 to this many requests first
	writes     int
}

func newFake(t *testing.T) *fakeDatadog {
	return &fakeDatadog{t: t, nextID: 5000, monitors: map[string]map[string]any{}, slos: map[string]map[string]any{},
		dashboards: map[string]map[string]any{}, reject: map[string]bool{}}
}

func (f *fakeDatadog) id() string { f.nextID++; return strconv.FormatInt(f.nextID, 10) }

func tagsOf(m map[string]any) []string { return stringList(m["tags"]) }

func (f *fakeDatadog) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("DD-APPLICATION-KEY") != "seed-app" || r.Header.Get("DD-API-KEY") != "api" {
		http.Error(w, `{"errors":["Forbidden"]}`, http.StatusForbidden)
		return
	}
	if f.limited > 0 {
		f.limited--
		w.Header().Set("X-RateLimit-Reset", "2")
		http.Error(w, "rate limited", http.StatusTooManyRequests)
		return
	}
	q := r.URL.Query()
	var body map[string]any
	if r.Method == http.MethodPost {
		f.writes++
		dec := json.NewDecoder(r.Body)
		dec.UseNumber()
		if err := dec.Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if r.Method == http.MethodDelete {
		f.writes++
	}
	bad := func(msg string) { http.Error(w, `{"errors":["`+msg+`"]}`, http.StatusBadRequest) }
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	path := r.URL.Path

	switch {
	case path == "/api/v1/monitor" && r.Method == http.MethodGet:
		var list []map[string]any
		for _, id := range sortedKeys(f.monitors) {
			m := f.monitors[id]
			if want := q.Get("monitor_tags"); want != "" && !hasTag(tagsOf(m), want) {
				continue
			}
			list = append(list, m)
		}
		lo, hi := pageBounds(len(list), q.Get("page"), q.Get("page_size"), false)
		reply(append([]map[string]any{}, list[lo:hi]...))

	case path == "/api/v1/monitor" && r.Method == http.MethodPost:
		typ, _ := body["type"].(string)
		if f.reject[typ] {
			bad("monitor type " + typ + " is not enabled for this org")
			return
		}
		query, _ := body["query"].(string)
		if strings.Contains(query, "@@") {
			bad("unresolved reference in query")
			return
		}
		if typ == "composite" {
			for _, ref := range regexp.MustCompile(`\d+`).FindAllString(query, -1) {
				if _, ok := f.monitors[ref]; !ok {
					bad("composite references unknown monitor " + ref)
					return
				}
			}
		}
		if typ == "slo alert" {
			sid := regexp.MustCompile(`burn_rate\("([^"]+)"\)`).FindStringSubmatch(query)
			if sid == nil || f.slos[sid[1]] == nil {
				bad("slo alert references unknown SLO")
				return
			}
		}
		if msg, _ := body["message"].(string); strings.Contains(msg, "@") {
			bad("test fake: seeded monitors must not notify anyone")
			return
		}
		id := f.id()
		n, _ := strconv.ParseInt(id, 10, 64)
		body["id"] = n
		f.monitors[id] = body
		reply(body)

	case strings.HasPrefix(path, "/api/v1/monitor/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(path, "/api/v1/monitor/")
		if f.monitors[id] == nil {
			http.NotFound(w, r)
			return
		}
		for _, m := range f.monitors {
			if m["type"] == "composite" && regexp.MustCompile(`\b`+id+`\b`).MatchString(fmt.Sprint(m["query"])) {
				bad("monitor is used by a composite monitor")
				return
			}
		}
		for _, s := range f.slos {
			for _, mid := range anyList(s["monitor_ids"]) {
				if fmt.Sprint(mid) == id {
					bad("monitor is used by an SLO")
					return
				}
			}
		}
		delete(f.monitors, id)
		reply(map[string]any{"deleted_monitor_id": id})

	case path == "/api/v1/slo" && r.Method == http.MethodGet:
		var list []map[string]any
		for _, id := range sortedKeys(f.slos) {
			s := f.slos[id]
			if want := q.Get("tags_query"); want != "" && !hasTag(tagsOf(s), want) {
				continue
			}
			list = append(list, s)
		}
		lo, hi := pageBounds(len(list), q.Get("offset"), q.Get("limit"), true)
		reply(map[string]any{"data": append([]map[string]any{}, list[lo:hi]...)})

	case path == "/api/v1/slo" && r.Method == http.MethodPost:
		for _, mid := range anyList(body["monitor_ids"]) {
			n, ok := mid.(json.Number)
			if !ok {
				bad("monitor_ids must be numbers")
				return
			}
			if f.monitors[n.String()] == nil {
				bad("SLO references unknown monitor " + n.String())
				return
			}
		}
		id := "slo" + f.id()
		body["id"] = id
		f.slos[id] = body
		reply(map[string]any{"data": []any{body}})

	case strings.HasPrefix(path, "/api/v1/slo/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(path, "/api/v1/slo/")
		if f.slos[id] == nil {
			http.NotFound(w, r)
			return
		}
		for _, d := range f.dashboards {
			if strings.Contains(mustJSON(d), `"slo_id":"`+id+`"`) {
				bad("SLO is used by a dashboard")
				return
			}
		}
		for _, m := range f.monitors {
			if strings.Contains(fmt.Sprint(m["query"]), id) {
				bad("SLO is used by a monitor")
				return
			}
		}
		delete(f.slos, id)
		reply(map[string]any{"data": []string{id}})

	case path == "/api/v1/dashboard" && r.Method == http.MethodGet:
		var list []map[string]any
		for _, id := range sortedKeys(f.dashboards) {
			d := f.dashboards[id]
			list = append(list, map[string]any{"id": id, "title": d["title"], "description": d["description"]})
		}
		lo, hi := pageBounds(len(list), q.Get("start"), q.Get("count"), true)
		reply(map[string]any{"dashboards": append([]map[string]any{}, list[lo:hi]...)})

	case path == "/api/v1/dashboard" && r.Method == http.MethodPost:
		raw := mustJSON(body)
		if strings.Contains(raw, "@@") {
			bad("unresolved reference in dashboard")
			return
		}
		for _, m := range regexp.MustCompile(`"alert_id":("?)([^",}]+)`).FindAllStringSubmatch(raw, -1) {
			if m[1] != `"` {
				bad("alert_id must be a string")
				return
			}
			if f.monitors[m[2]] == nil {
				bad("alert_id references unknown monitor " + m[2])
				return
			}
		}
		for _, m := range regexp.MustCompile(`"slo_id":"([^"]+)"`).FindAllStringSubmatch(raw, -1) {
			if f.slos[m[1]] == nil {
				bad("slo_id references unknown SLO")
				return
			}
		}
		id := "dash-" + f.id()
		f.dashboards[id] = body
		reply(map[string]any{"id": id})

	case strings.HasPrefix(path, "/api/v1/dashboard/") && r.Method == http.MethodDelete:
		id := strings.TrimPrefix(path, "/api/v1/dashboard/")
		if f.dashboards[id] == nil {
			http.NotFound(w, r)
			return
		}
		delete(f.dashboards, id)
		reply(map[string]any{"deleted_dashboard_id": id})

	default:
		f.t.Errorf("unexpected request %s %s", r.Method, r.URL)
		http.NotFound(w, r)
	}
}

func pageBounds(n int, pageOrStart, size string, offset bool) (int, int) {
	p, _ := strconv.Atoi(pageOrStart)
	s, _ := strconv.Atoi(size)
	lo := p * s
	if offset {
		lo = p
	}
	return min(lo, n), min(lo+s, n)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sortStrings(out)
	return out
}

func sortStrings(s []string) { sort.Strings(s) }

func anyList(v any) []any { l, _ := v.([]any); return l }

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func fakeClient(srv *httptest.Server) *Client {
	return &Client{BaseURL: srv.URL, APIKey: "api", AppKey: "seed-app", HTTP: srv.Client(),
		Sleep: func(context.Context, time.Duration) error { return nil }}
}

func TestPlanCountsAndOrder(t *testing.T) {
	p, err := BuildPlan(150, estateDir, DefaultMix)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 150 {
		t.Fatalf("planned %d items, want 150", len(p.Items))
	}
	c := p.Counts()
	// 29 estate assets (one Synthetics monitor skipped), 121 generated.
	if c[KindMonitor] != 21+85 || c[KindDashboard] != 5+24 || c[KindSLO] != 3+12 {
		t.Errorf("counts = %v", c)
	}
	if len(p.Skipped) != 1 {
		t.Errorf("skipped = %v", p.Skipped)
	}
	for _, it := range p.Items {
		if it.Kind == KindMonitor && it.Body["message"] != seedMessage {
			t.Errorf("%s: message not replaced", it.Key)
		}
		marked := hasTag(stringList(anyToStrings(it.Body["tags"])), Marker)
		if it.Kind == KindDashboard {
			key, ok := dashboardKey(fmt.Sprint(it.Body["description"]))
			marked = ok && key == it.Key
		}
		if !marked {
			t.Errorf("%s has no seed marker", it.Key)
		}
	}
}

func anyToStrings(v any) any {
	if s, ok := v.([]string); ok {
		out := make([]any, len(s))
		for i, x := range s {
			out[i] = x
		}
		return out
	}
	return v
}

func TestPlanRejects(t *testing.T) {
	if _, err := BuildPlan(10, estateDir, DefaultMix); err == nil || !strings.Contains(err.Error(), "estate") {
		t.Errorf("count below the estate size: err = %v", err)
	}
	if _, err := BuildPlan(0, "", DefaultMix); err == nil {
		t.Error("count 0 accepted")
	}
	p, err := BuildPlan(10, "", DefaultMix)
	if err != nil || len(p.Items) != 10 {
		t.Errorf("without the estate: %d items, err %v", len(p.Items), err)
	}
	for _, bad := range []string{"70,20", "50,50,50", "a,b,c", "-10,60,50"} {
		if _, err := ParseMix(bad); err == nil {
			t.Errorf("mix %q accepted", bad)
		}
	}
	if m, err := ParseMix("100,0,0"); err != nil || m.Monitors != 100 {
		t.Errorf("mix 100,0,0: %v %v", m, err)
	}
}

// Apply creates every asset with references resolved, a second apply creates
// nothing, and destroy removes exactly the seeded assets.
func TestApplyIdempotentAndDestroy(t *testing.T) {
	fake := newFake(t)
	srv := httptest.NewServer(fake)
	defer srv.Close()
	c := fakeClient(srv)
	ctx := context.Background()

	// Assets that exist before seeding and must survive destroy.
	fake.monitors["1"] = map[string]any{"id": 1, "type": "metric alert", "query": "avg(last_5m):avg:a{*} > 1", "tags": []any{"team:x"}}
	fake.slos["keep"] = map[string]any{"id": "keep", "tags": []any{"team:x"}}
	fake.dashboards["keep-dash"] = map[string]any{"title": "Mine", "description": "not seeded"}

	p, err := BuildPlan(120, estateDir, DefaultMix)
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Apply(ctx, p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Created != 120 || len(res.Failed) != 0 {
		t.Fatalf("apply: %+v", res)
	}
	if len(fake.monitors)+len(fake.slos)+len(fake.dashboards) != 123 {
		t.Errorf("account holds %d assets, want 123", len(fake.monitors)+len(fake.slos)+len(fake.dashboards))
	}

	writes := fake.writes
	res, err = c.Apply(ctx, p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Created != 0 || res.Existing != 120 || fake.writes != writes {
		t.Errorf("second apply: %+v, %d new writes", res, fake.writes-writes)
	}

	// Growing the count adds only the new assets.
	bigger, _ := BuildPlan(130, estateDir, DefaultMix)
	res, err = c.Apply(ctx, bigger, nil)
	if err != nil || res.Created != 10 || res.Existing != 120 {
		t.Errorf("apply 130 after 120: %+v, %v", res, err)
	}

	res, err = c.Destroy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Deleted != 130 || len(res.Failed) != 0 {
		t.Errorf("destroy: %+v", res)
	}
	if len(fake.monitors) != 1 || len(fake.slos) != 1 || len(fake.dashboards) != 1 {
		t.Errorf("after destroy: %d monitors, %d SLOs, %d dashboards, want the 3 unseeded ones",
			len(fake.monitors), len(fake.slos), len(fake.dashboards))
	}
}

// A refused asset is reported, its dependents are skipped, and the rest of
// the plan still runs.
func TestApplyContinuesAfterFailure(t *testing.T) {
	fake := newFake(t)
	fake.reject["query alert"] = true // the composite in the estate depends on two query alerts
	srv := httptest.NewServer(fake)
	defer srv.Close()
	p, err := BuildPlan(29, estateDir, DefaultMix)
	if err != nil {
		t.Fatal(err)
	}
	res, err := fakeClient(srv).Apply(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	reasons := map[string]string{}
	for _, f := range res.Failed {
		reasons[f.Key] = f.Err
	}
	if !strings.Contains(reasons["estate-monitor-300003"], "not enabled") {
		t.Errorf("300003: %q", reasons["estate-monitor-300003"])
	}
	if !strings.Contains(reasons["estate-monitor-300014"], "skipped: depends on failed") {
		t.Errorf("composite 300014: %q", reasons["estate-monitor-300014"])
	}
	if res.Created == 0 || res.Created+len(res.Failed) != 29 {
		t.Errorf("result: %+v", res)
	}
}

func TestRateLimitRetried(t *testing.T) {
	fake := newFake(t)
	fake.limited = 3
	srv := httptest.NewServer(fake)
	defer srv.Close()
	var waits []time.Duration
	c := fakeClient(srv)
	c.Sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	p, _ := BuildPlan(3, "", Mix{100, 0, 0})
	res, err := c.Apply(context.Background(), p, nil)
	if err != nil || res.Created != 3 {
		t.Fatalf("%+v %v", res, err)
	}
	if len(waits) != 3 || waits[0] != 2*time.Second {
		t.Errorf("waits = %v", waits)
	}
}

func TestRunGuards(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	readOnly := env(map[string]string{"DATADOG_API_KEY": "api", "DATADOG_APP_KEY": "read-only"})
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"apply needs --yes", []string{"apply", "--count", "5", "--estate", ""}, "--yes"},
		{"destroy needs --yes", []string{"destroy"}, "--yes"},
		{"seed key required", []string{"apply", "--count", "5", "--estate", "", "--yes"}, "DATADOG_SEED_APP_KEY"},
		{"status needs seed key", []string{"status"}, "DATADOG_SEED_APP_KEY"},
		{"count bounds", []string{"plan", "--count", "5000"}, "between"},
		{"unknown command", []string{"nuke"}, "unknown command"},
		{"bad mix", []string{"plan", "--count", "5", "--estate", "", "--mix", "1,2,3"}, "adds up"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := run(context.Background(), tc.args, &bytes.Buffer{}, readOnly)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"plan", "--count", "40"}, &out, readOnly); err != nil {
		// default --estate is relative to the repo root; the test runs in lab/ddseed
		if !strings.Contains(err.Error(), "no JSON files") {
			t.Error(err)
		}
	}
	out.Reset()
	if err := run(context.Background(), []string{"plan", "--count", "40", "--estate", estateDir}, &out, readOnly); err != nil || !strings.Contains(out.String(), "Plan: 40 assets") {
		t.Errorf("plan: %v\n%s", err, out.String())
	}
}

func TestResolve(t *testing.T) {
	ids := map[string]string{"estate-monitor-1": "77", "estate-slo-x": "abc"}
	got, err := resolve(map[string]any{
		"query":       ref("estate-monitor-1") + " && " + ref("estate-monitor-1"),
		"monitor_ids": []any{refNum("estate-monitor-1")},
		"nested":      map[string]any{"slo_id": ref("estate-slo-x"), "alert_id": ref("estate-monitor-1")},
		"plain":       3,
	}, ids)
	if err != nil {
		t.Fatal(err)
	}
	if got["query"] != "77 && 77" || got["monitor_ids"].([]any)[0] != int64(77) {
		t.Errorf("got %v", got)
	}
	n := got["nested"].(map[string]any)
	if n["slo_id"] != "abc" || n["alert_id"] != "77" {
		t.Errorf("nested = %v", n)
	}
	if _, err := resolve(map[string]any{"q": ref("missing")}, ids); err == nil {
		t.Error("an unknown reference resolved")
	}
}

// Every generated monitor's thresholds agree with its query, as the monitor
// API requires, even where the synthetic corpus deliberately disagrees.
func TestGeneratedThresholdsMatchQuery(t *testing.T) {
	mismatch := 0
	for i, m := range synth.Monitors(400) {
		if th, ok := m.Options["thresholds"].(map[string]any); ok && i%29 == 0 && th["critical"] != nil {
			mismatch++
		}
	}
	if mismatch == 0 {
		t.Fatal("the corpus no longer has threshold mismatches; this test checks nothing")
	}
	checked := 0
	for _, it := range generatedPlan(400, 0, 0) {
		if it.Kind != KindMonitor {
			continue
		}
		q, typ := it.Body["query"].(string), it.Body["type"].(string)
		opts := it.Body["options"].(map[string]any)
		th, has := opts["thresholds"].(map[string]any)
		if typ == "composite" {
			if has {
				t.Errorf("%s: a composite has thresholds", it.Key)
			}
			continue
		}
		m := trailingComparison.FindStringSubmatch(q)
		if m == nil {
			continue
		}
		checked++
		want, _ := strconv.ParseFloat(m[2], 64)
		if !has || th["critical"] != want {
			t.Errorf("%s: critical %v, query says %s %v", it.Key, th["critical"], m[1], want)
			continue
		}
		if w, ok := th["warning"].(float64); ok {
			above := m[1] == ">" || m[1] == ">="
			if (above && w >= want) || (!above && w <= want) {
				t.Errorf("%s: warning %v is not less severe than critical %v for %s", it.Key, w, want, m[1])
			}
		}
		if strings.Contains(q, "anomalies(") && opts["threshold_windows"] == nil {
			t.Errorf("%s: anomaly monitor without threshold_windows", it.Key)
		}
	}
	if checked < 300 {
		t.Errorf("only %d monitors checked", checked)
	}
}

// The seeder's write-capable key goes only to a Datadog site, and never
// follows a redirect.
func TestNewClientSite(t *testing.T) {
	env := map[string]string{"DATADOG_API_KEY": "k", "DATADOG_SEED_APP_KEY": "a"}
	get := func(k string) string { return env[k] }
	env["DD_SITE"] = "evil.example"
	if _, err := newClient(get); err == nil {
		t.Error("a non-Datadog site was accepted")
	}
	env["DD_SITE"] = "datadoghq.eu"
	c, err := newClient(get)
	if err != nil || c.BaseURL != "https://api.datadoghq.eu" || c.HTTP.CheckRedirect == nil {
		t.Errorf("client %+v, err %v", c, err)
	}
}
