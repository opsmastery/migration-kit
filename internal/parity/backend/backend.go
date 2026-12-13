// Package backend queries the two sides of a parity check: an open
// Prometheus-compatible backend and the old vendor. Every call is a read.
//
// See docs/design/parity.md.
package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Point is one sample.
type Point struct {
	T time.Time
	V float64
}

// Series is one labelled series.
type Series struct {
	Labels map[string]string
	Points []Point
}

// Key is a stable string form of the label set, for pairing series.
func (s Series) Key() string { return LabelKey(s.Labels) }

// LabelKey renders labels sorted by name, as {a="1",b="2"}.
func LabelKey(l map[string]string) string {
	keys := make([]string, 0, len(l))
	for k := range l {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteByte('{')
	for i, k := range keys {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "%s=%q", k, l[k])
	}
	b.WriteByte('}')
	return b.String()
}

// Querier runs a range query.
type Querier interface {
	QueryRange(ctx context.Context, query string, start, end time.Time, step time.Duration) ([]Series, error)
}

const maxErrBody = 512

func get(ctx context.Context, hc *http.Client, u string, hdr http.Header, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	maps.Copy(req.Header, hdr)
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		msg := string(body)
		if len(msg) > maxErrBody {
			msg = msg[:maxErrBody] + "..."
		}
		return fmt.Errorf("%s: HTTP %d: %s", req.URL.Path, resp.StatusCode, strings.TrimSpace(msg))
	}
	return json.Unmarshal(body, out)
}

// Prometheus queries a Prometheus-compatible HTTP API.
type Prometheus struct {
	URL    string // e.g. http://127.0.0.1:9090
	Header http.Header
	HTTP   *http.Client
}

func (p *Prometheus) client() *http.Client {
	if p.HTTP != nil {
		return p.HTTP
	}
	// A redirect to another host would get p.Header (which may carry
	// credentials); same-host redirects, as from a proxy, are fine.
	return &http.Client{Timeout: 60 * time.Second, CheckRedirect: sameHost}
}

func sameHost(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if req.URL.Host != via[0].URL.Host {
		return fmt.Errorf("refused a redirect to another host (%s)", req.URL.Host)
	}
	if via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
		return fmt.Errorf("refused a redirect from https to %s", req.URL.Scheme)
	}
	return nil
}

type promResp struct {
	Status    string `json:"status"`
	ErrorType string `json:"errorType"`
	Error     string `json:"error"`
	Data      struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Metric map[string]string `json:"metric"`
			Values [][2]any          `json:"values"`
			Value  [2]any            `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

func promPoint(v [2]any) (Point, error) {
	ts, ok := v[0].(float64)
	if !ok {
		return Point{}, errors.New("bad timestamp")
	}
	s, ok := v[1].(string)
	if !ok {
		return Point{}, errors.New("bad value")
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return Point{}, err
	}
	sec, frac := math.Modf(ts)
	return Point{T: time.Unix(int64(sec), int64(frac*1e9)).UTC(), V: f}, nil
}

func (p *Prometheus) do(ctx context.Context, path string, q url.Values) ([]Series, error) {
	var r promResp
	if err := get(ctx, p.client(), strings.TrimRight(p.URL, "/")+path+"?"+q.Encode(), p.Header, &r); err != nil {
		return nil, fmt.Errorf("prometheus: %w", err)
	}
	if r.Status != "success" {
		return nil, fmt.Errorf("prometheus: %s: %s", r.ErrorType, r.Error)
	}
	var out []Series
	for _, res := range r.Data.Result {
		s := Series{Labels: res.Metric}
		if s.Labels == nil {
			s.Labels = map[string]string{}
		}
		vals := res.Values
		if r.Data.ResultType == "vector" {
			vals = [][2]any{res.Value}
		}
		for _, v := range vals {
			pt, err := promPoint(v)
			if err != nil {
				return nil, fmt.Errorf("prometheus: %w", err)
			}
			s.Points = append(s.Points, pt)
		}
		out = append(out, s)
	}
	return out, nil
}

// MaxPointsPerQuery is the most steps one range query asks for. Prometheus
// refuses more than 11,000 points per series; staying well under it leaves
// room for the end point and for servers with a lower limit.
const MaxPointsPerQuery = 10000

// QueryRange runs /api/v1/query_range. A range longer than
// MaxPointsPerQuery steps is split into consecutive chunks on the same step
// grid, and each series' points are joined in time order.
func (p *Prometheus) QueryRange(ctx context.Context, query string, start, end time.Time, step time.Duration) ([]Series, error) {
	if step <= 0 {
		return nil, errors.New("prometheus: step must be positive")
	}
	chunk := time.Duration(MaxPointsPerQuery-1) * step
	byKey := map[string]*Series{}
	var order []string
	for from := start; !from.After(end); from = from.Add(chunk + step) {
		to := from.Add(chunk)
		if to.After(end) {
			to = end
		}
		q := url.Values{}
		q.Set("query", query)
		q.Set("start", strconv.FormatInt(from.Unix(), 10))
		q.Set("end", strconv.FormatInt(to.Unix(), 10))
		q.Set("step", strconv.FormatFloat(step.Seconds(), 'f', -1, 64))
		part, err := p.do(ctx, "/api/v1/query_range", q)
		if err != nil {
			return nil, err
		}
		for _, s := range part {
			k := s.Key()
			if byKey[k] == nil {
				byKey[k] = &Series{Labels: s.Labels}
				order = append(order, k)
			}
			byKey[k].Points = append(byKey[k].Points, s.Points...)
		}
		if !to.Before(end) {
			break
		}
	}
	out := make([]Series, 0, len(order))
	for _, k := range order {
		out = append(out, *byKey[k])
	}
	return out, nil
}

// Query runs an instant query at t.
func (p *Prometheus) Query(ctx context.Context, query string, t time.Time) ([]Series, error) {
	q := url.Values{}
	q.Set("query", query)
	q.Set("time", strconv.FormatInt(t.Unix(), 10))
	return p.do(ctx, "/api/v1/query", q)
}

// Datadog queries the Datadog metrics query and events APIs.
type Datadog struct {
	BaseURL string // https://api.datadoghq.com
	APIKey  string
	AppKey  string
	HTTP    *http.Client
}

func (d *Datadog) client() *http.Client {
	if d.HTTP != nil {
		return d.HTTP
	}
	// No redirects: Go would forward DD-API-KEY to the target.
	return &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (d *Datadog) header() http.Header {
	h := http.Header{}
	h.Set("DD-API-KEY", d.APIKey)
	h.Set("DD-APPLICATION-KEY", d.AppKey)
	return h
}

type ddQueryResp struct {
	Status string `json:"status"`
	Error  string `json:"error"`
	Series []struct {
		Metric    string        `json:"metric"`
		Scope     string        `json:"scope"`
		TagSet    []string      `json:"tag_set"`
		Pointlist [][2]*float64 `json:"pointlist"`
	} `json:"series"`
}

// QueryRange runs GET /api/v1/query over [start, end]. Datadog chooses its
// own rollup interval for long windows; step is ignored here and points are
// aligned by the comparison.
func (d *Datadog) QueryRange(ctx context.Context, query string, start, end time.Time, _ time.Duration) ([]Series, error) {
	q := url.Values{}
	q.Set("query", query)
	q.Set("from", strconv.FormatInt(start.Unix(), 10))
	q.Set("to", strconv.FormatInt(end.Unix(), 10))
	var r ddQueryResp
	if err := get(ctx, d.client(), strings.TrimRight(d.BaseURL, "/")+"/api/v1/query?"+q.Encode(), d.header(), &r); err != nil {
		return nil, fmt.Errorf("datadog: %w", err)
	}
	if r.Status == "error" {
		return nil, fmt.Errorf("datadog: %s", r.Error)
	}
	var out []Series
	for _, s := range r.Series {
		tags := s.TagSet
		if len(tags) == 0 && s.Scope != "" && s.Scope != "*" {
			tags = strings.Split(s.Scope, ",")
		}
		labels := map[string]string{}
		for _, t := range tags {
			k, v, ok := strings.Cut(strings.TrimSpace(t), ":")
			if ok {
				labels[k] = v
			}
		}
		ser := Series{Labels: labels}
		for _, p := range s.Pointlist {
			if p[0] == nil || p[1] == nil {
				continue // a gap
			}
			ms := int64(*p[0])
			ser.Points = append(ser.Points, Point{T: time.UnixMilli(ms).UTC(), V: *p[1]})
		}
		out = append(out, ser)
	}
	return out, nil
}

// MonitorEvent is one state change of a monitor.
type MonitorEvent struct {
	T      time.Time
	Status string // error, warn, ok, ...
	Group  string // the monitor group, for multi alerts
}

// MonitorEvents lists a monitor's events in [start, end] from
// GET /api/v2/events, oldest first.
func (d *Datadog) MonitorEvents(ctx context.Context, monitorID int64, start, end time.Time) ([]MonitorEvent, error) {
	var out []MonitorEvent
	cursor := ""
	for range 1000 {
		q := url.Values{}
		q.Set("filter[query]", fmt.Sprintf("@monitor.id:%d", monitorID))
		q.Set("filter[from]", strconv.FormatInt(start.UnixMilli(), 10))
		q.Set("filter[to]", strconv.FormatInt(end.UnixMilli(), 10))
		q.Set("sort", "timestamp")
		q.Set("page[limit]", "1000")
		if cursor != "" {
			q.Set("page[cursor]", cursor)
		}
		var r struct {
			Data []struct {
				Attributes struct {
					Timestamp  eventTime `json:"timestamp"`
					Status     string    `json:"status"`
					MonitorID  int64     `json:"monitor_id"`
					Attributes struct {
						Status    string    `json:"status"`
						MonitorID int64     `json:"monitor_id"`
						Timestamp eventTime `json:"timestamp"`
						Monitor   struct {
							Groups []string `json:"groups"`
						} `json:"monitor"`
					} `json:"attributes"`
				} `json:"attributes"`
			} `json:"data"`
			Meta struct {
				Page struct {
					After string `json:"after"`
				} `json:"page"`
			} `json:"meta"`
		}
		if err := get(ctx, d.client(), strings.TrimRight(d.BaseURL, "/")+"/api/v2/events?"+q.Encode(), d.header(), &r); err != nil {
			return nil, fmt.Errorf("datadog: %w", err)
		}
		for _, e := range r.Data {
			a := e.Attributes
			// The fields sit in the nested attributes object; accept them one
			// level up too.
			mid, status := a.Attributes.MonitorID, a.Attributes.Status
			if mid == 0 {
				mid = a.MonitorID
			}
			if status == "" {
				status = a.Status
			}
			if mid != 0 && mid != monitorID {
				continue
			}
			at := a.Timestamp.t
			if at.IsZero() {
				at = a.Attributes.Timestamp.t
			}
			if at.IsZero() {
				return nil, errors.New("datadog: an event has no timestamp")
			}
			ev := MonitorEvent{T: at.UTC(), Status: status}
			if len(a.Attributes.Monitor.Groups) > 0 {
				ev.Group = strings.Join(a.Attributes.Monitor.Groups, ",")
			}
			out = append(out, ev)
		}
		if r.Meta.Page.After == "" || len(r.Data) == 0 {
			break
		}
		cursor = r.Meta.Page.After
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].T.Before(out[j].T) })
	return out, nil
}

// eventTime decodes an event timestamp: an RFC 3339 string (the v2 schema's
// attributes.timestamp) or milliseconds since the epoch (the nested one).
type eventTime struct{ t time.Time }

func (e *eventTime) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return nil
	}
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		t, err := time.Parse(time.RFC3339Nano, s)
		if err != nil {
			return fmt.Errorf("event timestamp: %w", err)
		}
		e.t = t
		return nil
	}
	var ms int64
	if err := json.Unmarshal(b, &ms); err != nil {
		return fmt.Errorf("event timestamp: %w", err)
	}
	e.t = time.UnixMilli(ms)
	return nil
}

// CanaryCount returns how many opsmk_canary samples for run Datadog holds
// in [start, end): the canary rolled up to counts per minute, summed over
// every series. Only whole minutes inside the window count, so a window
// that does not start on a minute boundary loses its first part minute.
func (d *Datadog) CanaryCount(ctx context.Context, run string, start, end time.Time) (float64, error) {
	ss, err := d.QueryRange(ctx, fmt.Sprintf("sum:opsmk_canary{run:%s}.rollup(count, 60)", run), start, end, time.Minute)
	if err != nil {
		return 0, err
	}
	total := 0.0
	for _, s := range ss {
		for _, p := range s.Points {
			if !p.T.Before(start) && p.T.Before(end) {
				total += p.V
			}
		}
	}
	return total, nil
}
