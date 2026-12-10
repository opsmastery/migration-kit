package datadog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// testClient points a client at srv and records rate-limit waits instead of
// sleeping.
func testClient(srv *httptest.Server, waits *[]time.Duration) *Client {
	return &Client{
		apiKey: "k", appKey: "a", baseURL: srv.URL, httpClient: srv.Client(),
		sleep: func(_ context.Context, d time.Duration) error {
			*waits = append(*waits, d)
			return nil
		},
	}
}

// Monitors are paged with page and page_size until a short page.
func TestListMonitorsPaginates(t *testing.T) {
	total := monitorPageSize*2 + 7
	var mu sync.Mutex
	var pages []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method %s: the reader must be read-only", r.Method)
		}
		q := r.URL.Query()
		mu.Lock()
		pages = append(pages, q.Get("page")+"/"+q.Get("page_size"))
		mu.Unlock()
		page, _ := strconv.Atoi(q.Get("page"))
		size, _ := strconv.Atoi(q.Get("page_size"))
		var batch []Monitor
		for i := page * size; i < total && i < (page+1)*size; i++ {
			batch = append(batch, Monitor{ID: int64(i + 1), Name: fmt.Sprint("m", i)})
		}
		if batch == nil {
			batch = []Monitor{}
		}
		_ = json.NewEncoder(w).Encode(batch)
	}))
	defer srv.Close()

	var waits []time.Duration
	got, err := testClient(srv, &waits).listMonitors(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != total {
		t.Errorf("got %d monitors, want %d", len(got), total)
	}
	want := []string{"0/100", "1/100", "2/100"}
	if strings.Join(pages, ",") != strings.Join(want, ",") {
		t.Errorf("pages requested = %v, want %v", pages, want)
	}
}

// An exact multiple of the page size ends on an empty page.
func TestListSLOsPaginatesWithOffset(t *testing.T) {
	var offsets []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		offsets = append(offsets, q.Get("offset"))
		n := 0
		if q.Get("offset") == "0" {
			n = sloPageSize
		}
		data := make([]SLO, n)
		for i := range data {
			data[i] = SLO{ID: fmt.Sprint("s", i), Type: "monitor"}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()
	var waits []time.Duration
	got, err := testClient(srv, &waits).listSLOs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != sloPageSize || strings.Join(offsets, ",") != "0,100" {
		t.Errorf("got %d SLOs over offsets %v", len(got), offsets)
	}
}

// A 429 waits for X-RateLimit-Reset, then retries the same request.
func TestRateLimitRetry(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls <= 2 {
			w.Header().Set("X-RateLimit-Reset", "7")
			w.Header().Set("X-RateLimit-Remaining", "0")
			http.Error(w, "rate limited", http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`[{"id": 1, "name": "m", "type": "metric alert", "query": "avg(last_5m):avg:a{*} > 1"}]`))
	}))
	defer srv.Close()

	var waits []time.Duration
	got, err := testClient(srv, &waits).listMonitors(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || calls != 3 {
		t.Errorf("got %d monitors after %d calls, want 1 after 3", len(got), calls)
	}
	if len(waits) != 2 || waits[0] != 7*time.Second {
		t.Errorf("waits = %v, want two 7s waits", waits)
	}
}

// Retries are bounded; the final error says it was rate limited.
func TestRateLimitGivesUp(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}))
	defer srv.Close()

	var waits []time.Duration
	_, err := testClient(srv, &waits).listMonitors(context.Background())
	if !IsRateLimited(err) {
		t.Fatalf("err = %v, want a rate-limit APIError", err)
	}
	if calls != maxRetries+1 {
		t.Errorf("calls = %d, want %d", calls, maxRetries+1)
	}
}

func TestRateLimitWait(t *testing.T) {
	for _, tc := range []struct {
		header string
		want   time.Duration
	}{
		{"", time.Second},
		{"junk", time.Second},
		{"0", time.Second},
		{"3", 3 * time.Second},
		{"3600", maxWait},
	} {
		h := http.Header{}
		if tc.header != "" {
			h.Set("X-RateLimit-Reset", tc.header)
		}
		if got := rateLimitWait(h); got != tc.want {
			t.Errorf("Reset %q: wait %v, want %v", tc.header, got, tc.want)
		}
	}
}

// A cancelled context stops a rate-limit wait.
func TestRateLimitHonoursContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-RateLimit-Reset", "30")
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c := &Client{apiKey: "k", appKey: "a", baseURL: srv.URL, httpClient: srv.Client()}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.listMonitors(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want deadline exceeded", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Error("wait ignored the context")
	}
}

// Other errors fail at once, with a bounded body and no retry.
func TestAPIErrorNotRetried(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		http.Error(w, strings.Repeat("x", 5000), http.StatusForbidden)
	}))
	defer srv.Close()
	var waits []time.Duration
	_, err := testClient(srv, &waits).listMonitors(context.Background())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusForbidden {
		t.Fatalf("err = %v, want a 403 APIError", err)
	}
	if calls != 1 || len(apiErr.Body) > maxErrorBody+len("…") {
		t.Errorf("calls = %d, body length %d", calls, len(apiErr.Body))
	}
}

func TestNewClientForSite(t *testing.T) {
	for site, want := range map[string]string{
		"":                  "https://api.datadoghq.com",
		"datadoghq.eu":      "https://api.datadoghq.eu",
		"us5.datadoghq.com": "https://api.us5.datadoghq.com",
	} {
		c, err := NewClientForSite("k", "a", site)
		if err != nil || c.baseURL != want {
			t.Errorf("site %q: baseURL %q, err %v; want %q", site, c.baseURL, err, want)
		}
	}
	for _, bad := range []string{"https://datadoghq.eu", "evil.com/path", "a b", "user@host", "evil.com", "datadoghq.com.evil.com", "evildatadoghq.com", "DATADOGHQ.EU"} {
		if _, err := NewClientForSite("k", "a", bad); err == nil {
			t.Errorf("site %q accepted", bad)
		}
	}
}

func TestAppURL(t *testing.T) {
	for site, want := range map[string]string{
		"":                  "https://app.datadoghq.com",
		"datadoghq.com":     "https://app.datadoghq.com",
		"datadoghq.eu":      "https://app.datadoghq.eu",
		"ddog-gov.com":      "https://app.ddog-gov.com",
		"us3.datadoghq.com": "https://us3.datadoghq.com",
		"us5.datadoghq.com": "https://us5.datadoghq.com",
		"ap1.datadoghq.com": "https://ap1.datadoghq.com",
	} {
		if got := AppURL(site); got != want {
			t.Errorf("AppURL(%q) = %q, want %q", site, got, want)
		}
	}
}

// Links back to the original assets point at the extracted site.
func TestOriginLinksFollowSite(t *testing.T) {
	c, err := NewClientForSite("k", "a", "datadoghq.eu")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	m, err := c.monitorToAsset(ctx, Monitor{ID: 42, Name: "m", Query: "avg(last_5m):avg:system.load.1{*} > 1"})
	if err != nil {
		t.Fatal(err)
	}
	d, err := c.dashboardToAsset(ctx, Dashboard{ID: "abc-def-ghi", Name: "d"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := c.sloToAsset(ctx, SLO{ID: "0123abcd", Name: "s", Type: "monitor"})
	if err != nil {
		t.Fatal(err)
	}
	for got, want := range map[string]string{
		m.Origin.URL: "https://app.datadoghq.eu/monitors/42",
		d.Origin.URL: "https://app.datadoghq.eu/dashboard/abc-def-ghi",
		s.Origin.URL: "https://app.datadoghq.eu/slo/0123abcd",
	} {
		if got != want {
			t.Errorf("origin URL %q, want %q", got, want)
		}
	}
}

// A redirect is not followed, so the keys never reach another host.
func TestNoRedirect(t *testing.T) {
	leaked := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = r.Header.Get("DD-API-KEY") != ""
		_, _ = w.Write([]byte("[]"))
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	}))
	defer srv.Close()
	c := &Client{apiKey: "k", appKey: "a", baseURL: srv.URL, httpClient: &http.Client{CheckRedirect: NoRedirect}}
	if _, err := c.listMonitors(context.Background()); err == nil {
		t.Error("a redirect was accepted")
	}
	if leaked {
		t.Error("the API key was sent to the redirect target")
	}
	if prod, _ := NewClientForSite("k", "a", ""); prod.httpClient.CheckRedirect == nil {
		t.Error("the production client follows redirects")
	}
}

// A server that never sends a short page is stopped.
func TestPageCap(t *testing.T) {
	old := maxPages
	maxPages = 3
	defer func() { maxPages = old }()
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		full := make([]map[string]int, monitorPageSize)
		for i := range full {
			full[i] = map[string]int{"id": i}
		}
		_ = json.NewEncoder(w).Encode(full)
	}))
	defer srv.Close()
	c := &Client{apiKey: "k", appKey: "a", baseURL: srv.URL, httpClient: srv.Client()}
	if _, err := c.listMonitors(context.Background()); err == nil || !strings.Contains(err.Error(), "full pages") || calls != 3 {
		t.Errorf("err %v after %d calls", err, calls)
	}
}
