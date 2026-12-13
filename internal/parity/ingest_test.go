package parity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/opsmastery/migration-kit/internal/parity/backend"
	"github.com/opsmastery/migration-kit/internal/parity/promtest"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

// fakeQ answers a query with the series of the first rule whose key is a
// substring of the query.
type fakeQ struct {
	rules []fakeRule
	err   error
}

type fakeRule struct {
	match  string
	series []backend.Series
}

func (f fakeQ) QueryRange(_ context.Context, q string, _, end time.Time, _ time.Duration) ([]backend.Series, error) {
	if f.err != nil {
		return nil, f.err
	}
	for _, r := range f.rules {
		if strings.Contains(q, r.match) {
			return r.series, nil
		}
	}
	return nil, nil
}

func val(labels map[string]string, v float64) backend.Series {
	return backend.Series{Labels: labels, Points: []backend.Point{{T: p0, V: v}}}
}

var win = Window{Start: p0.Add(-10 * time.Minute), End: p0}

func TestCheckCanary(t *testing.T) {
	side := func(v float64) backend.Querier {
		return fakeQ{rules: []fakeRule{{"opsmk_canary", []backend.Series{val(nil, v)}}}}
	}
	c := CheckCanary(context.Background(), map[string]backend.Querier{"open": side(600), "vendor": side(600)}, "r1", 600, win, DefaultIngestRule)
	if c.Status != StatusPass {
		t.Errorf("%+v", c)
	}
	c = CheckCanary(context.Background(), map[string]backend.Querier{"open": side(480), "vendor": side(600)}, "r1", 600, win, DefaultIngestRule)
	if c.Status != StatusFail || !strings.Contains(c.Summary, "80.0%") {
		t.Errorf("loss: %+v", c)
	}
	if c := CheckCanary(context.Background(), map[string]backend.Querier{"open": side(1)}, "r1", 0, win, DefaultIngestRule); c.Status != StatusUnproven {
		t.Errorf("nothing written: %+v", c)
	}
	if c := CheckCanary(context.Background(), map[string]backend.Querier{"open": fakeQ{err: errors.New("down")}}, "r1", 10, win, DefaultIngestRule); c.Status != StatusUnproven {
		t.Errorf("error: %+v", c)
	}
}

func TestCheckCounters(t *testing.T) {
	e := func(name string, v float64) backend.Series { return val(map[string]string{"exporter": name}, v) }
	q := func(open float64, failed float64) backend.Querier {
		return fromZero(fakeQ{rules: []fakeRule{
			{"otelcol_receiver_accepted", []backend.Series{val(nil, 1000)}},
			{"send_failed", []backend.Series{e("otlphttp/open", failed)}},
			{"otelcol_exporter_sent", []backend.Series{e("forward/metrics-open", 1000), e("otlphttp/open", open), e("otlphttp/vendor", 1000)}},
		}})
	}
	if c := CheckCounters(context.Background(), q(1000, 0), nil, win, DefaultIngestRule); c.Status != StatusPass || len(c.Details) != 2 {
		t.Errorf("even: %+v", c)
	}
	if c := CheckCounters(context.Background(), q(900, 0), nil, win, DefaultIngestRule); c.Status != StatusFail || !strings.Contains(c.Summary, "otlphttp/open") {
		t.Errorf("dropped: %+v", c)
	}
	if c := CheckCounters(context.Background(), q(1000, 5), nil, win, DefaultIngestRule); c.Status != StatusFail {
		t.Errorf("send failures: %+v", c)
	}
	if c := CheckCounters(context.Background(), q(1000, 0), []string{"otlphttp/open", "otlphttp/missing"}, win, DefaultIngestRule); c.Status != StatusFail || !strings.Contains(c.Summary, "missing") {
		t.Errorf("named exporter absent: %+v", c)
	}
	if c := CheckCounters(context.Background(), fakeQ{}, nil, win, DefaultIngestRule); c.Status != StatusUnproven {
		t.Errorf("no data: %+v", c)
	}
}

func TestCheckTopSeries(t *testing.T) {
	n := func(name string, v float64) backend.Series { return val(map[string]string{"__name__": name}, v) }
	ref := fakeQ{rules: []fakeRule{{"topk", []backend.Series{n("opsmk_canary", 50), n("gen", 1)}}}}
	full := fakeQ{rules: []fakeRule{{"count by", []backend.Series{n("opsmk_canary", 50), n("gen", 1)}}}}
	lossy := fakeQ{rules: []fakeRule{{"count by", []backend.Series{n("opsmk_canary", 40), n("gen", 1)}}}}
	if c := CheckTopSeries(context.Background(), ref, full, "", win, DefaultIngestRule); c.Status != StatusPass {
		t.Errorf("%+v", c)
	}
	c := CheckTopSeries(context.Background(), ref, lossy, "", win, DefaultIngestRule)
	if c.Status != StatusFail || !strings.Contains(c.Summary, "opsmk_canary: 50 series on the reference side, 40") {
		t.Errorf("loss: %+v", c)
	}
	if c := CheckTopSeries(context.Background(), fakeQ{}, full, "", win, DefaultIngestRule); c.Status != StatusUnproven {
		t.Errorf("empty ref: %+v", c)
	}
}

func TestCheckRejections(t *testing.T) {
	q := fakeQ{rules: []fakeRule{{"refused_metric", []backend.Series{val(nil, 0)}}, {"failed_metric", []backend.Series{val(nil, 3)}}}}
	if c := CheckRejections(context.Background(), q, win); c.Status != StatusFail || !strings.Contains(c.Summary, "failed_metric_points grew by 3") {
		t.Errorf("%+v", c)
	}
	if c := CheckRejections(context.Background(), fakeQ{}, win); c.Status != StatusUnproven {
		t.Errorf("none present: %+v", c)
	}
}

func TestOverall(t *testing.T) {
	if Overall([]Check{{Status: StatusPass}, {Status: StatusUnproven}}) != StatusUnproven ||
		Overall([]Check{{Status: StatusUnproven}, {Status: StatusFail}}) != StatusFail ||
		Overall([]Check{{Status: StatusPass}}) != StatusPass {
		t.Error("overall")
	}
}

func TestCanarySend(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/metrics" || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("%s %s", r.URL.Path, r.Header.Get("Content-Type"))
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
	}))
	defer srv.Close()
	if err := (Canary{Endpoint: srv.URL, Run: "r1", Series: 3, Namespace: "opsmk-lab"}).Send(context.Background(), p0); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(got)
	for _, s := range []string{`"name":"opsmk_canary"`, `"stringValue":"r1"`, `"stringValue":"2"`, `"stringValue":"opsmk-lab"`} {
		if !strings.Contains(string(b), s) {
			t.Errorf("payload lacks %s: %s", s, b)
		}
	}
}

// recQ records queries and answers like fakeQ.
type recQ struct {
	fakeQ
	seen *[]string
}

func (r recQ) QueryRange(ctx context.Context, q string, s, e time.Time, st time.Duration) ([]backend.Series, error) {
	*r.seen = append(*r.seen, q)
	return r.fakeQ.QueryRange(ctx, q, s, e, st)
}

// An enqueue failure counts even when the exporter has no send-failure
// series (a + b in PromQL would drop it).
func TestCheckCountersEnqueueOnly(t *testing.T) {
	e := func(name string, v float64) backend.Series { return val(map[string]string{"exporter": name}, v) }
	q := fromZero(fakeQ{rules: []fakeRule{
		{"otelcol_receiver_accepted", []backend.Series{val(nil, 1000)}},
		{"enqueue_failed", []backend.Series{e("otlphttp/open", 7)}},
		{"otelcol_exporter_sent", []backend.Series{e("otlphttp/open", 1000)}},
	}})
	if c := CheckCounters(context.Background(), q, nil, win, DefaultIngestRule); c.Status != StatusFail || !strings.Contains(c.Summary, "7 points") {
		t.Errorf("enqueue failure: %+v", c)
	}
}

// The other side is counted within the same selector as the reference.
func TestCheckTopSeriesUsesMatchOnBothSides(t *testing.T) {
	n := func(name string, v float64) backend.Series { return val(map[string]string{"__name__": name}, v) }
	ref := fakeQ{rules: []fakeRule{{"topk", []backend.Series{n("gen", 5)}}}}
	var seen []string
	other := recQ{fakeQ{rules: []fakeRule{{"count by", []backend.Series{n("gen", 5)}}}}, &seen}
	match := `{service_namespace="opsmk-lab"}`
	CheckTopSeries(context.Background(), ref, other, match, win, DefaultIngestRule)
	if len(seen) != 1 || !strings.Contains(seen[0], match) {
		t.Errorf("other-side query %v does not apply %s", seen, match)
	}
	if len(seen) == 1 {
		if _, err := prometheus.ParsePromQL(seen[0]); err != nil {
			t.Errorf("other-side query does not parse: %v", err)
		}
	}
}

// A gateway that restarted within the window plus RestartMargin makes the
// counter comparison unproven, not failed; one up long enough is compared.
func TestCheckCountersAfterRestart(t *testing.T) {
	e := func(name string, v float64) backend.Series { return val(map[string]string{"exporter": name}, v) }
	q := func(uptime float64) backend.Querier {
		return fromZero(fakeQ{rules: []fakeRule{
			{"otelcol_process_uptime", []backend.Series{val(nil, uptime)}},
			{"otelcol_receiver_accepted", []backend.Series{val(nil, 1232)}},
			{"otelcol_exporter_sent", []backend.Series{e("otlphttp/open", 1255)}},
		}})
	}
	// win is 10 minutes: 600s + 60s margin.
	c := CheckCounters(context.Background(), q(620), nil, win, DefaultIngestRule)
	if c.Status != StatusUnproven || !strings.Contains(c.Summary, "restarted") {
		t.Errorf("restart in the window: %+v", c)
	}
	if c := CheckCounters(context.Background(), q(3600), nil, win, DefaultIngestRule); c.Status != StatusFail {
		t.Errorf("up long enough, 1.8%% gap: %+v", c)
	}
}

// windowQ answers like start for queries ending at the window's start and
// like end otherwise, with every point stamped at the query's end.
type windowQ struct{ start, end fakeQ }

func (w windowQ) QueryRange(ctx context.Context, q string, s, e time.Time, st time.Duration) ([]backend.Series, error) {
	f := w.end
	if e.Equal(win.Start) {
		f = w.start
	}
	ss, err := f.QueryRange(ctx, q, s, e, st)
	out := make([]backend.Series, len(ss))
	for i, x := range ss {
		out[i] = backend.Series{Labels: x.Labels}
		for _, p := range x.Points {
			out[i].Points = append(out[i].Points, backend.Point{T: e, V: p.V})
		}
	}
	return out, err
}

// fromZero is f at the window's end, with no counters at its start.
func fromZero(f fakeQ) backend.Querier { return windowQ{end: f} }

// Counts are end minus start: a series that already held 15,800 at the
// start counts only its growth, and one created in the window (the
// canary's http transport) counts from 0, so no gap appears from series
// born at different scrapes.
func TestCheckCountersEndMinusStart(t *testing.T) {
	e := func(name string, v float64) backend.Series { return val(map[string]string{"exporter": name}, v) }
	q := windowQ{
		start: fakeQ{rules: []fakeRule{
			{"otelcol_receiver_accepted", []backend.Series{val(nil, 15800)}},
			{"otelcol_exporter_sent", []backend.Series{e("otlphttp/open", 15800), e("otlphttp/vendor", 15800)}},
		}},
		end: fakeQ{rules: []fakeRule{
			{"otelcol_process_uptime", []backend.Series{val(nil, 3600)}},
			{"otelcol_receiver_accepted", []backend.Series{val(nil, 15800+1346)}},
			{"otelcol_exporter_sent", []backend.Series{e("otlphttp/open", 15800+1346), e("otlphttp/vendor", 15800+1346)}},
		}},
	}
	c := CheckCounters(context.Background(), q, nil, win, DefaultIngestRule)
	if c.Status != StatusPass || !strings.Contains(c.Summary, "1346 points") {
		t.Errorf("growth only: %+v", c)
	}
	// An exporter born in the window counts from 0.
	q.start.rules[1].series = []backend.Series{e("otlphttp/open", 15800)}
	q.end.rules[2].series = []backend.Series{e("otlphttp/open", 15800+1346), e("otlphttp/vendor", 1346)}
	if c := CheckCounters(context.Background(), q, nil, win, DefaultIngestRule); c.Status != StatusPass {
		t.Errorf("exporter born in the window: %+v", c)
	}
	// A counter that went down (a reset) is unproven.
	q.end.rules[2].series = []backend.Series{e("otlphttp/open", 100), e("otlphttp/vendor", 1346)}
	if c := CheckCounters(context.Background(), q, nil, win, DefaultIngestRule); c.Status != StatusUnproven {
		t.Errorf("reset: %+v", c)
	}
}

// After a restart at minute 3, the new process's counter is first scraped
// at minute 6. The lookback still returns the old process's 900 through
// minute 5; sinceStart leaves it out, so the start of a window there
// counts from 0.
func TestSinceStartDropsOldProcess(t *testing.T) {
	series := []string{`sent{exporter="open"} 900 900 900 _ _ _ 150 300`}
	expr := "sum by (exporter) (" + sinceStart("sent", time.Unix(3*60, 0)) + ")"
	got, err := promtest.Active(expr, series, time.Minute, 8)
	if err != nil {
		t.Fatal(err)
	}
	if want := []int{6, 7}; fmt.Sprint(got[`{exporter="open"}`]) != fmt.Sprint(want) {
		t.Errorf("minutes with a value: %v, want %v", got, want)
	}
	if got, _ := promtest.Active("sum by (exporter) (sent)", series, time.Minute, 8); len(got[`{exporter="open"}`]) != 8 {
		t.Errorf("without the limit the old value should carry over: %v", got)
	}
}

// fakeCounter counts the canary its own way, as Datadog does.
type fakeCounter struct {
	fakeQ
	n float64
}

func (f fakeCounter) CanaryCount(context.Context, string, time.Time, time.Time) (float64, error) {
	return f.n, nil
}

// A side with its own canary count is asked for it, not sent PromQL.
func TestCheckCanaryCounter(t *testing.T) {
	prom := fakeQ{rules: []fakeRule{{"opsmk_canary", []backend.Series{val(nil, 600)}}}}
	c := CheckCanary(context.Background(), map[string]backend.Querier{"open": prom, "vendor": fakeCounter{fakeQ: fakeQ{err: errors.New("no PromQL here")}, n: 540}}, "r1", 600, win, DefaultIngestRule)
	if c.Status != StatusFail || !strings.Contains(strings.Join(c.Details, "\n"), "vendor holds 540 of 600") {
		t.Errorf("%+v", c)
	}
}
