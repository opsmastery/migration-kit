package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Client is a minimal Datadog API client for the seeder. Unlike opsmk's
// reader it writes, so it lives here, outside the opsmk binary.
type Client struct {
	BaseURL string
	APIKey  string
	AppKey  string
	HTTP    *http.Client
	// Sleep waits before a rate-limited retry; tests replace it.
	Sleep func(context.Context, time.Duration) error
}

const (
	maxRetries = 5
	maxWait    = 60 * time.Second
	pageSize   = 100
)

// apiError is a non-success response.
type apiError struct {
	Method, Path string
	Status       int
	Body         string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("%s %s: %d %s: %s", e.Method, e.Path, e.Status, http.StatusText(e.Status), e.Body)
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, in, out any) error {
	u := c.BaseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var payload []byte
	if in != nil {
		var err error
		if payload, err = json.Marshal(in); err != nil {
			return err
		}
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("DD-API-KEY", c.APIKey)
		req.Header.Set("DD-APPLICATION-KEY", c.AppKey)
		req.Header.Set("Accept", "application/json")
		if in != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			return err
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		_ = resp.Body.Close()
		if err != nil {
			return err
		}
		if resp.StatusCode == http.StatusTooManyRequests && attempt < maxRetries {
			if err := c.wait(ctx, resetWait(resp.Header)); err != nil {
				return err
			}
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			msg := string(body)
			if len(msg) > 512 {
				msg = msg[:512] + "…"
			}
			return &apiError{Method: method, Path: path, Status: resp.StatusCode, Body: msg}
		}
		if out != nil && len(body) > 0 {
			if err := json.Unmarshal(body, out); err != nil {
				return fmt.Errorf("%s %s: decoding response: %w", method, path, err)
			}
		}
		return nil
	}
}

func (c *Client) wait(ctx context.Context, d time.Duration) error {
	if c.Sleep != nil {
		return c.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func resetWait(h http.Header) time.Duration {
	secs, err := strconv.Atoi(strings.TrimSpace(h.Get("X-RateLimit-Reset")))
	if err != nil || secs < 1 {
		return time.Second
	}
	return min(time.Duration(secs)*time.Second, maxWait)
}

// Seeded is an asset the seeder created earlier, found by its marker.
type Seeded struct {
	Key  string
	Kind Kind
	ID   string
	Type string // monitor type, for delete ordering
}

// Existing lists every seeded asset in the account, keyed by plan key.
// An asset with the marker but no key tag is listed under a made-up key, so
// destroy still removes it.
func (c *Client) Existing(ctx context.Context) (map[string]Seeded, error) {
	found := map[string]Seeded{}
	add := func(s Seeded) {
		if s.Key == "" {
			s.Key = string(s.Kind) + "-unkeyed-" + s.ID
		}
		found[s.Key] = s
	}

	for page := 0; ; page++ {
		var batch []struct {
			ID   int64    `json:"id"`
			Type string   `json:"type"`
			Tags []string `json:"tags"`
		}
		q := url.Values{"monitor_tags": {Marker}, "page": {strconv.Itoa(page)}, "page_size": {strconv.Itoa(pageSize)}}
		if err := c.do(ctx, http.MethodGet, "/api/v1/monitor", q, nil, &batch); err != nil {
			return nil, err
		}
		for _, m := range batch {
			if hasTag(m.Tags, Marker) {
				add(Seeded{Key: keyFromTags(m.Tags), Kind: KindMonitor, ID: strconv.FormatInt(m.ID, 10), Type: m.Type})
			}
		}
		if len(batch) < pageSize {
			break
		}
	}

	for offset := 0; ; offset += pageSize {
		var res struct {
			Data []struct {
				ID   string   `json:"id"`
				Tags []string `json:"tags"`
			} `json:"data"`
		}
		q := url.Values{"tags_query": {Marker}, "limit": {strconv.Itoa(pageSize)}, "offset": {strconv.Itoa(offset)}}
		if err := c.do(ctx, http.MethodGet, "/api/v1/slo", q, nil, &res); err != nil {
			return nil, err
		}
		for _, s := range res.Data {
			if hasTag(s.Tags, Marker) {
				add(Seeded{Key: keyFromTags(s.Tags), Kind: KindSLO, ID: s.ID})
			}
		}
		if len(res.Data) < pageSize {
			break
		}
	}

	for start := 0; ; start += pageSize {
		var res struct {
			Dashboards []struct {
				ID          string `json:"id"`
				Description string `json:"description"`
			} `json:"dashboards"`
		}
		q := url.Values{"count": {strconv.Itoa(pageSize)}, "start": {strconv.Itoa(start)}}
		if err := c.do(ctx, http.MethodGet, "/api/v1/dashboard", q, nil, &res); err != nil {
			return nil, err
		}
		for _, d := range res.Dashboards {
			if key, ok := dashboardKey(d.Description); ok {
				add(Seeded{Key: key, Kind: KindDashboard, ID: d.ID})
			}
		}
		if len(res.Dashboards) < pageSize {
			break
		}
	}
	return found, nil
}

func hasTag(tags []string, want string) bool {
	for _, t := range tags {
		if t == want {
			return true
		}
	}
	return false
}

func keyFromTags(tags []string) string {
	for _, t := range tags {
		if strings.HasPrefix(t, keyTagPrefix) {
			return strings.TrimPrefix(t, keyTagPrefix)
		}
	}
	return ""
}

// Result summarises an apply or destroy.
type Result struct {
	Created, Existing, Deleted int
	Failed                     []Failure
}

// Failure is one asset the API refused, or that was skipped because an
// asset it depends on failed.
type Failure struct {
	Key, Name string
	Err       string
}

// Apply creates every planned asset that does not exist yet, in plan order,
// resolving references to the IDs of assets created earlier or found
// already. A failed asset does not stop the run; its dependents are skipped.
func (c *Client) Apply(ctx context.Context, p Plan, progress func(done, total int)) (Result, error) {
	existing, err := c.Existing(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("listing seeded assets: %w", err)
	}
	ids := map[string]string{}
	for k, s := range existing {
		ids[k] = s.ID
	}
	var res Result
	failed := map[string]bool{}
	for i, it := range p.Items {
		if progress != nil {
			progress(i, len(p.Items))
		}
		if _, ok := ids[it.Key]; ok {
			res.Existing++
			continue
		}
		var missing []string
		for _, d := range it.Deps {
			if failed[d] {
				missing = append(missing, d)
			}
		}
		if len(missing) > 0 {
			failed[it.Key] = true
			res.Failed = append(res.Failed, Failure{it.Key, it.Name, "skipped: depends on failed " + strings.Join(missing, ", ")})
			continue
		}
		body, err := resolve(it.Body, ids)
		if err != nil {
			return res, fmt.Errorf("%s: %w", it.Key, err)
		}
		id, err := c.create(ctx, it.Kind, body)
		if err != nil {
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			failed[it.Key] = true
			res.Failed = append(res.Failed, Failure{it.Key, it.Name, err.Error()})
			continue
		}
		ids[it.Key] = id
		res.Created++
	}
	if progress != nil {
		progress(len(p.Items), len(p.Items))
	}
	return res, nil
}

func (c *Client) create(ctx context.Context, kind Kind, body map[string]any) (string, error) {
	switch kind {
	case KindMonitor:
		var out struct {
			ID int64 `json:"id"`
		}
		if err := c.do(ctx, http.MethodPost, "/api/v1/monitor", nil, body, &out); err != nil {
			return "", err
		}
		if out.ID == 0 {
			return "", errors.New("monitor created without an id in the response")
		}
		return strconv.FormatInt(out.ID, 10), nil
	case KindSLO:
		var out struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := c.do(ctx, http.MethodPost, "/api/v1/slo", nil, body, &out); err != nil {
			return "", err
		}
		if len(out.Data) == 0 || out.Data[0].ID == "" {
			return "", errors.New("SLO created without an id in the response")
		}
		return out.Data[0].ID, nil
	case KindDashboard:
		var out struct {
			ID string `json:"id"`
		}
		if err := c.do(ctx, http.MethodPost, "/api/v1/dashboard", nil, body, &out); err != nil {
			return "", err
		}
		if out.ID == "" {
			return "", errors.New("dashboard created without an id in the response")
		}
		return out.ID, nil
	}
	return "", fmt.Errorf("unknown kind %q", kind)
}

// Destroy deletes every asset carrying the seed marker, and nothing else:
// dashboards first, then monitors that reference others, then SLOs, then the
// remaining monitors, so nothing is deleted while something still uses it.
func (c *Client) Destroy(ctx context.Context) (Result, error) {
	existing, err := c.Existing(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("listing seeded assets: %w", err)
	}
	var order [4][]Seeded
	for _, s := range existing {
		switch {
		case s.Kind == KindDashboard:
			order[0] = append(order[0], s)
		case s.Kind == KindMonitor && (s.Type == "composite" || s.Type == "slo alert"):
			order[1] = append(order[1], s)
		case s.Kind == KindSLO:
			order[2] = append(order[2], s)
		default:
			order[3] = append(order[3], s)
		}
	}
	var res Result
	for _, group := range order {
		sortSeeded(group)
		for _, s := range group {
			var path string
			switch s.Kind {
			case KindDashboard:
				path = "/api/v1/dashboard/" + url.PathEscape(s.ID)
			case KindSLO:
				path = "/api/v1/slo/" + url.PathEscape(s.ID)
			default:
				path = "/api/v1/monitor/" + url.PathEscape(s.ID)
			}
			if err := c.do(ctx, http.MethodDelete, path, nil, nil, nil); err != nil {
				if ctx.Err() != nil {
					return res, ctx.Err()
				}
				res.Failed = append(res.Failed, Failure{Key: s.Key, Err: err.Error()})
				continue
			}
			res.Deleted++
		}
	}
	return res, nil
}

func sortSeeded(s []Seeded) { sort.Slice(s, func(i, j int) bool { return s[i].Key < s[j].Key }) }

// refRE matches a reference; numPrefix marks a value that must become a
// number (monitor_ids), written by refNum.
var refRE = regexp.MustCompile(`@@ref:([a-z0-9-]+)@@`)

const numPrefix = "@@num@@"

// resolve returns a copy of body with every "@@ref:<key>@@" replaced by the
// key's ID. A value written by refNum becomes a JSON number.
func resolve(body map[string]any, ids map[string]string) (map[string]any, error) {
	out, err := resolveValue(body, ids)
	if err != nil {
		return nil, err
	}
	return out.(map[string]any), nil
}

func resolveValue(v any, ids map[string]string) (any, error) {
	switch x := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(x))
		for k, val := range x {
			r, err := resolveValue(val, ids)
			if err != nil {
				return nil, err
			}
			m[k] = r
		}
		return m, nil
	case []any:
		l := make([]any, len(x))
		for i, val := range x {
			r, err := resolveValue(val, ids)
			if err != nil {
				return nil, err
			}
			l[i] = r
		}
		return l, nil
	case string:
		if !strings.Contains(x, "@@ref:") {
			return x, nil
		}
		var resolveErr error
		out := refRE.ReplaceAllStringFunc(strings.TrimPrefix(x, numPrefix), func(m string) string {
			key := refRE.FindStringSubmatch(m)[1]
			id, ok := ids[key]
			if !ok {
				resolveErr = fmt.Errorf("reference to %s, which does not exist yet", key)
				return m
			}
			return id
		})
		if resolveErr != nil {
			return nil, resolveErr
		}
		if strings.HasPrefix(x, numPrefix) {
			n, err := strconv.ParseInt(out, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("%s resolved to %q, not a number", x, out)
			}
			return n, nil
		}
		return out, nil
	}
	return v, nil
}
