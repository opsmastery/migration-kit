package parity

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/opsmastery/migration-kit/internal/parity/backend"
)

// Check is one ingest parity check's verdict.
type Check struct {
	Name    string   `json:"name"`
	Status  Status   `json:"status"`
	Summary string   `json:"summary"`
	Details []string `json:"details,omitempty"`
}

// IngestRule holds the Step 0 thresholds (docs/design/parity.md).
type IngestRule struct {
	MinCanaryShare float64 // share of expected canary samples each side must hold
	MaxCounterDiff float64 // largest relative gap between a branch's sent count and the intake's
	MinSeriesShare float64 // share of a top-N metric's series the other side must hold
	TopN           int
}

// DefaultIngestRule: 99% of canary samples, counters within 1%, 99% of series, top 20.
var DefaultIngestRule = IngestRule{MinCanaryShare: 0.99, MaxCounterDiff: 0.01, MinSeriesShare: 0.99, TopN: 20}

// Window is the comparison window, ending a settle time before "now".
type Window struct {
	Start, End time.Time
}

func (w Window) promRange() string {
	return strconv.FormatInt(int64(w.End.Sub(w.Start).Seconds()), 10) + "s"
}

// last returns the value of each series' last point, keyed by labels.
func last(ss []backend.Series) map[string]float64 {
	out := map[string]float64{}
	for _, s := range ss {
		if len(s.Points) > 0 {
			out[s.Key()] = s.Points[len(s.Points)-1].V
		}
	}
	return out
}

// instant runs an instant-style query through QueryRange at end.
func instant(ctx context.Context, q backend.Querier, query string, at time.Time) ([]backend.Series, error) {
	return q.QueryRange(ctx, query, at.Add(-time.Minute), at, time.Minute)
}

// CanaryCounter is a side that counts canary samples its own way, such as
// Datadog, which has no PromQL.
type CanaryCounter interface {
	CanaryCount(ctx context.Context, run string, start, end time.Time) (float64, error)
}

// CanaryCount is how many canary samples for run side holds in the window.
func CanaryCount(ctx context.Context, side backend.Querier, run string, w Window) (float64, error) {
	if cc, ok := side.(CanaryCounter); ok {
		return cc.CanaryCount(ctx, run, w.Start, w.End)
	}
	ss, err := instant(ctx, side, fmt.Sprintf(`sum(count_over_time(opsmk_canary{run=%q}[%s]))`, run, w.promRange()), w.End)
	if err != nil {
		return 0, err
	}
	got := 0.0
	for _, v := range last(ss) {
		got += v
	}
	return got, nil
}

// CheckCanary checks each side holds the canary samples written for run.
// expected is the number of samples written in the window.
func CheckCanary(ctx context.Context, sides map[string]backend.Querier, run string, expected int, w Window, r IngestRule) Check {
	c := Check{Name: "canary"}
	if expected <= 0 {
		c.Status, c.Summary = StatusUnproven, "no canary samples were written in the window"
		return c
	}
	worst := 1.0
	names := sortedNames(sides)
	for _, name := range names {
		got, err := CanaryCount(ctx, sides[name], run, w)
		if err != nil {
			c.Status, c.Summary = StatusUnproven, fmt.Sprintf("%s: %v", name, err)
			return c
		}
		share := got / float64(expected)
		worst = math.Min(worst, share)
		c.Details = append(c.Details, fmt.Sprintf("%s holds %.0f of %d canary samples (%.1f%%)", name, got, expected, share*100))
	}
	if worst < r.MinCanaryShare {
		c.Status, c.Summary = StatusFail, fmt.Sprintf("a side holds %.1f%% of the canary samples (need %.0f%%)", worst*100, r.MinCanaryShare*100)
	} else {
		c.Status, c.Summary = StatusPass, "both sides hold the canary samples"
	}
	return c
}

// RestartMargin is how long before the window the gateway must already have
// been running for its counters to compare: a few scrapes, so every
// exporter's series exists before the window starts.
const RestartMargin = time.Minute

// CheckCounters compares each terminal exporter's sent metric points with
// the points the gateway accepted, over the window, from wherever the
// gateway's own metrics are stored. Exporters named forward/... are
// connectors inside the gateway and are skipped unless listed.
func CheckCounters(ctx context.Context, q backend.Querier, exporters []string, w Window, r IngestRule) Check {
	c := Check{Name: "exporter counters"}
	rng := w.promRange()
	// The counts are the counters' values at the window's end minus their
	// values at its start, summed: a series created in the window (the
	// canary's transport, an exporter's first point) counts from 0. Not
	// increase(): it extrapolates each series from its own first and last
	// samples, so series born at different scrapes disagree by a percent
	// or two with nothing lost. Both counters come from the same scrape.
	//
	// A restart resets the counters, which this cannot see through: a
	// gateway up for less than the window plus RestartMargin is reported.
	//
	// After a restart, a counter the new process has not yet created (an
	// exporter's, before its first send) still returns the old process's
	// last value through the lookback. So only samples taken after the
	// current process started count: an older one counts as 0.
	var since time.Time
	if up, err := instant(ctx, q, `min(otelcol_process_uptime)`, w.End); err == nil {
		v, ok := last(up)["{}"]
		if ok {
			since = w.End.Add(-time.Duration(v * float64(time.Second)))
		}
		// Better, the start from the uptime sample's own time: the value at
		// w.End can be a scrape interval old.
		if st, err := instant(ctx, q, `max(timestamp(otelcol_process_uptime) - otelcol_process_uptime)`, w.End); err == nil {
			if t, ok := last(st)["{}"]; ok && t > 0 {
				since = time.Unix(0, int64(t*float64(time.Second)))
			}
		}
		if ok && v < w.End.Sub(w.Start).Seconds()+RestartMargin.Seconds() {
			c.Status = StatusUnproven
			c.Summary = fmt.Sprintf("the gateway has been up %.0fs, less than the window plus %s: it restarted, so its counters cannot be compared; rerun once it has run longer", v, RestartMargin)
			return c
		}
	}
	accBy, err := deltaBy(ctx, q, "otelcol_receiver_accepted_metric_points", "", since, w)
	if err != nil {
		c.Status, c.Summary = StatusUnproven, err.Error()
		return c
	}
	accepted := accBy[""]
	sentBy, err := deltaBy(ctx, q, "otelcol_exporter_sent_metric_points", "exporter", since, w)
	if err != nil {
		c.Status, c.Summary = StatusUnproven, err.Error()
		return c
	}
	for e, v := range sentBy {
		if v < 0 {
			c.Status, c.Summary = StatusUnproven, fmt.Sprintf("%s's sent counter went down in the window (a reset): the counts cannot be compared", e)
			return c
		}
	}
	if accepted < 0 {
		c.Status, c.Summary = StatusUnproven, "the accepted counter went down in the window (a reset): the counts cannot be compared"
		return c
	}
	// Each failure counter on its own: in PromQL a + b keeps only the
	// exporters present in both, which would hide a failure whose other
	// counter is absent.
	var failed []backend.Series
	for _, m := range []string{"otelcol_exporter_send_failed_metric_points", "otelcol_exporter_enqueue_failed_metric_points"} {
		f, err := instant(ctx, q, fmt.Sprintf(`sum by (exporter) (increase(%s[%s]))`, m, rng), w.End)
		if err != nil {
			c.Status, c.Summary = StatusUnproven, err.Error()
			return c
		}
		failed = append(failed, f...)
	}
	want := map[string]bool{}
	for _, e := range exporters {
		want[e] = true
	}
	bySent := map[string]float64{}
	for e, v := range sentBy {
		if (len(want) > 0 && !want[e]) || (len(want) == 0 && strings.HasPrefix(e, "forward")) {
			continue
		}
		bySent[e] = v
	}
	if accepted == 0 || len(bySent) == 0 {
		c.Status, c.Summary = StatusUnproven, "the gateway's counters show no metric points in the window"
		return c
	}
	c.Status, c.Summary = StatusPass, fmt.Sprintf("every branch sent what the gateway accepted (%.0f points)", accepted)
	for _, e := range sortedKeys(bySent) {
		gap := math.Abs(bySent[e]-accepted) / accepted
		c.Details = append(c.Details, fmt.Sprintf("%s sent %.0f of %.0f accepted points (%.2f%% gap)", e, bySent[e], accepted, gap*100))
		if gap > r.MaxCounterDiff {
			c.Status, c.Summary = StatusFail, fmt.Sprintf("%s sent %.2f%% fewer or more points than the gateway accepted", e, gap*100)
		}
		if len(want) > 0 {
			delete(want, e)
		}
	}
	for e := range want {
		c.Status, c.Summary = StatusFail, fmt.Sprintf("exporter %s reported nothing", e)
	}
	for _, s := range failed {
		if v := lastValue(s); v > 0 {
			c.Status = StatusFail
			c.Summary = fmt.Sprintf("%s failed to send or enqueue %.0f points (retries may have delivered them; the failures still count)", s.Labels["exporter"], v)
			c.Details = append(c.Details, c.Summary)
		}
	}
	return c
}

// sinceStart selects metric's series whose latest sample is newer than
// since (the current process's start; zero for no limit), so a value the
// lookback carries over from before a restart is left out.
func sinceStart(metric string, since time.Time) string {
	if since.IsZero() {
		return metric
	}
	return fmt.Sprintf("(%s and timestamp(%s) > %d)", metric, metric, since.Unix())
}

// deltaBy sums metric (a counter), grouped by label ("" for one sum), at
// the window's start and end and returns end minus start per group. Only
// samples newer than since count; a group absent at the start counts
// from 0.
func deltaBy(ctx context.Context, q backend.Querier, metric, label string, since time.Time, w Window) (map[string]float64, error) {
	sel := sinceStart(metric, since)
	query := fmt.Sprintf("sum(%s)", sel)
	if label != "" {
		query = fmt.Sprintf("sum by (%s) (%s)", label, sel)
	}
	at := func(t time.Time) (map[string]float64, error) {
		ss, err := instant(ctx, q, query, t)
		if err != nil {
			return nil, err
		}
		out := map[string]float64{}
		for _, s := range ss {
			if len(s.Points) > 0 && !s.Points[len(s.Points)-1].T.Before(t.Add(-time.Minute)) {
				out[s.Labels[label]] = s.Points[len(s.Points)-1].V
			}
		}
		return out, nil
	}
	end, err := at(w.End)
	if err != nil {
		return nil, err
	}
	start, err := at(w.Start)
	if err != nil {
		return nil, err
	}
	for k, v := range end {
		end[k] = v - start[k]
	}
	return end, nil
}

func lastValue(s backend.Series) float64 {
	if len(s.Points) == 0 {
		return 0
	}
	return s.Points[len(s.Points)-1].V
}

// CheckTopSeries compares series counts of the reference side's N largest
// metrics (within match, a PromQL selector such as
// {service_namespace="opsmk-lab"}) with the other side.
func CheckTopSeries(ctx context.Context, ref, other backend.Querier, match string, w Window, r IngestRule) Check {
	c := Check{Name: "top-N series"}
	if match == "" {
		match = `{__name__=~".+"}`
	}
	refC, err := instant(ctx, ref, fmt.Sprintf(`topk(%d, count by (__name__) (%s))`, r.TopN, match), w.End)
	if err != nil {
		c.Status, c.Summary = StatusUnproven, "reference: "+err.Error()
		return c
	}
	if len(refC) == 0 {
		c.Status, c.Summary = StatusUnproven, "the reference side has no series matching "+match
		return c
	}
	names := []string{}
	refN := map[string]float64{}
	for _, s := range refC {
		n := s.Labels["__name__"]
		names = append(names, n)
		refN[n] = lastValue(s)
	}
	sort.Strings(names)
	// The other side is counted with the same selector, so series outside
	// match cannot make up for loss inside it.
	sel := fmt.Sprintf(`count by (__name__) (%s) and on (__name__) count by (__name__) ({__name__=~%q})`, match, strings.Join(escapeRegex(names), "|"))
	otherC, err := instant(ctx, other, sel, w.End)
	if err != nil {
		c.Status, c.Summary = StatusUnproven, "other: "+err.Error()
		return c
	}
	otherN := map[string]float64{}
	for _, s := range otherC {
		otherN[s.Labels["__name__"]] = lastValue(s)
	}
	c.Status, c.Summary = StatusPass, fmt.Sprintf("the other side holds the series of the %d largest metrics", len(names))
	for _, n := range names {
		share := otherN[n] / refN[n]
		line := fmt.Sprintf("%s: %.0f series on the reference side, %.0f on the other (%.1f%%)", n, refN[n], otherN[n], share*100)
		c.Details = append(c.Details, line)
		if share < r.MinSeriesShare {
			c.Status, c.Summary = StatusFail, line
		}
	}
	return c
}

func escapeRegex(ss []string) []string {
	out := make([]string, len(ss))
	r := strings.NewReplacer(".", `\.`, "+", `\+`, "*", `\*`, "?", `\?`, "(", `\(`, ")", `\)`, "[", `\[`, "]", `\]`, "|", `\|`, "^", `\^`, "$", `\$`)
	for i, s := range ss {
		out[i] = r.Replace(s)
	}
	return out
}

// rejectionCounters are counters that grow when a backend or the gateway
// refuses data.
var rejectionCounters = []string{
	"otelcol_receiver_refused_metric_points",
	"otelcol_receiver_failed_metric_points",
	"prometheus_tsdb_out_of_bound_samples_total",
	"prometheus_tsdb_out_of_order_samples_total",
	"prometheus_target_scrapes_sample_out_of_order_total",
}

// CheckRejections fails when any rejection counter grew in the window.
// Counters that are absent are listed; the check is unproven when none are
// present.
func CheckRejections(ctx context.Context, q backend.Querier, w Window) Check {
	c := Check{Name: "rejections"}
	found := 0
	c.Status = StatusPass
	for _, name := range rejectionCounters {
		ss, err := instant(ctx, q, fmt.Sprintf(`sum(increase(%s[%s]))`, name, w.promRange()), w.End)
		if err != nil {
			c.Status, c.Summary = StatusUnproven, err.Error()
			return c
		}
		if len(ss) == 0 {
			c.Details = append(c.Details, name+": not present")
			continue
		}
		found++
		v := lastValue(ss[0])
		c.Details = append(c.Details, fmt.Sprintf("%s: +%.0f", name, v))
		if v > 0 {
			c.Status, c.Summary = StatusFail, fmt.Sprintf("%s grew by %.0f", name, v)
		}
	}
	switch {
	case found == 0:
		c.Status, c.Summary = StatusUnproven, "no rejection counter is available"
	case c.Status == StatusPass:
		c.Summary = fmt.Sprintf("no rejections in %d counters", found)
	}
	return c
}

// Overall is pass only when every check passes; any fail fails; otherwise
// unproven, or limited when no check is unproven and at least one is
// limited. A status it does not know is never a pass.
func Overall(cs []Check) Status {
	st := StatusPass
	for _, c := range cs {
		switch c.Status {
		case StatusPass:
		case StatusFail:
			return StatusFail
		case StatusLimited:
			if st == StatusPass {
				st = StatusLimited
			}
		default:
			st = StatusUnproven
		}
	}
	return st
}

func sortedNames(m map[string]backend.Querier) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedKeys(m map[string]float64) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Canary writes the opsmk_canary gauge through an OTLP/HTTP endpoint (the
// gateway's intake), so it reaches every branch. Series is the number of
// label values ("series" = 0..Series-1) written per tick.
type Canary struct {
	Endpoint  string // e.g. http://127.0.0.1:14318
	Run       string
	Series    int
	Namespace string // service.namespace resource attribute
	HTTP      *http.Client
}

// Send writes one sample per series at t.
func (c Canary) Send(ctx context.Context, t time.Time) error {
	type kv = map[string]any
	attr := func(k, v string) kv { return kv{"key": k, "value": kv{"stringValue": v}} }
	var points []kv
	for i := range c.Series {
		points = append(points, kv{
			"timeUnixNano": strconv.FormatInt(t.UnixNano(), 10),
			"asDouble":     1,
			"attributes":   []kv{attr("run", c.Run), attr("series", strconv.Itoa(i))},
		})
	}
	res := []kv{attr("service.name", "opsmk-canary")}
	if c.Namespace != "" {
		res = append(res, attr("service.namespace", c.Namespace))
	}
	body := kv{"resourceMetrics": []kv{{
		"resource": kv{"attributes": res},
		"scopeMetrics": []kv{{
			"scope":   kv{"name": "opsmk"},
			"metrics": []kv{{"name": "opsmk_canary", "gauge": kv{"dataPoints": points}}},
		}},
	}}}
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.Endpoint, "/")+"/v1/metrics", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("canary: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("canary: %s returned HTTP %d", req.URL, resp.StatusCode)
	}
	return nil
}
