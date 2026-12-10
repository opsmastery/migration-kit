package parity

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/opsmastery/migration-kit/internal/parity/backend"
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
		return fakeQ{rules: []fakeRule{
			{"otelcol_receiver_accepted", []backend.Series{val(nil, 1000)}},
			{"send_failed", []backend.Series{e("otlphttp/open", failed)}},
			{"otelcol_exporter_sent", []backend.Series{e("forward/metrics-open", 1000), e("otlphttp/open", open), e("otlphttp/vendor", 1000)}},
		}}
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
	q := fakeQ{rules: []fakeRule{
		{"otelcol_receiver_accepted", []backend.Series{val(nil, 1000)}},
		{"enqueue_failed", []backend.Series{e("otlphttp/open", 7)}},
		{"otelcol_exporter_sent", []backend.Series{e("otlphttp/open", 1000)}},
	}}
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
