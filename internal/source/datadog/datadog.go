// Package datadog reads dashboards, monitors and SLOs from Datadog.
//
// The reader is read-only: it only sends GET requests to documented API v1
// endpoints. Response shapes follow the Datadog API reference
// (docs.datadoghq.com/api/latest), checked on 2026-12-09:
//
//   - GET /api/v1/monitor returns a bare JSON array; paged with page and
//     page_size; monitor ids are integers.
//   - GET /api/v1/dashboard returns {"dashboards": [...]} summaries without
//     widgets; paged with count and start. Widget queries need the
//     per-dashboard endpoint, which is planned with the M2 dashboard reader.
//   - GET /api/v1/slo returns {"data": [...]}; paged with limit and offset.
//
// Rate limits: a 429 response is retried after X-RateLimit-Reset seconds
// (relative, per Datadog's rate-limit docs), up to a bounded number of times.
package datadog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
)

// DefaultSite is the Datadog site used when none is given.
const DefaultSite = "datadoghq.com"

const (
	monitorPageSize   = 100
	dashboardPageSize = 100
	sloPageSize       = 100

	// maxRetries is how many times one request is retried after a 429.
	maxRetries = 5
	// maxWait caps a single rate-limit wait, whatever the header says.
	maxWait = 60 * time.Second
	// maxErrorBody bounds how much of an error response is quoted.
	maxErrorBody = 512
)

// Client is a read-only Datadog API client.
type Client struct {
	apiKey     string
	appKey     string
	baseURL    string
	appURL     string // web UI base for asset links; empty means US1
	httpClient *http.Client
	// sleep waits between rate-limited retries; tests replace it.
	sleep func(context.Context, time.Duration) error
}

// NewClient creates a client for the default site (datadoghq.com).
func NewClient(apiKey, appKey string) *Client {
	c, _ := NewClientForSite(apiKey, appKey, DefaultSite)
	return c
}

// NewClientForSite creates a client for a Datadog site such as
// "datadoghq.eu" or "us5.datadoghq.com" (the value of DD_SITE).
func NewClientForSite(apiKey, appKey, site string) (*Client, error) {
	site = strings.TrimSpace(site)
	if site == "" {
		site = DefaultSite
	}
	if err := checkSite(site); err != nil {
		return nil, err
	}
	return &Client{
		apiKey:     apiKey,
		appKey:     appKey,
		baseURL:    "https://api." + site,
		appURL:     AppURL(site),
		httpClient: &http.Client{Timeout: 30 * time.Second, CheckRedirect: NoRedirect},
	}, nil
}

// AppURL is the web UI base URL for a Datadog site, used for links back to
// the original assets. Regional sites are their own UI host
// (us3.datadoghq.com, ap1.datadoghq.com); the others use an app. prefix
// (app.datadoghq.com, app.datadoghq.eu, app.ddog-gov.com).
func AppURL(site string) string {
	site = strings.TrimSpace(site)
	if site == "" {
		site = DefaultSite
	}
	if strings.Count(site, ".") >= 2 {
		return "https://" + site
	}
	return "https://app." + site
}

// app is the UI base for this client's asset links.
func (c *Client) app() string {
	if c.appURL == "" {
		return AppURL(DefaultSite)
	}
	return c.appURL
}

// Snapshot reads all monitors, dashboards and SLOs from Datadog.
func (c *Client) Snapshot(ctx context.Context) (*ir.Snapshot, error) {
	snapshot := &ir.Snapshot{
		SchemaVersion: ir.SchemaVersion,
		Vendor:        "datadog",
		ExtractedAt:   time.Now().UTC(),
		Assets:        []ir.Asset{},

		DependenciesRecorded: true,
	}

	monitors, err := c.listMonitors(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list monitors: %w", err)
	}
	for _, monitor := range monitors {
		asset, err := c.monitorToAsset(ctx, monitor)
		if err != nil {
			return nil, fmt.Errorf("failed to convert monitor %d: %w", monitor.ID, err)
		}
		snapshot.Assets = append(snapshot.Assets, *asset)
	}

	dashboards, err := c.listDashboards(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list dashboards: %w", err)
	}
	for _, summary := range dashboards {
		dashboard, err := c.dashboardDetail(ctx, summary.ID)
		if err != nil {
			return nil, fmt.Errorf("failed to read dashboard %s: %w", summary.ID, err)
		}
		asset, err := c.dashboardToAsset(ctx, dashboard)
		if err != nil {
			return nil, fmt.Errorf("failed to convert dashboard %s: %w", dashboard.ID, err)
		}
		snapshot.Assets = append(snapshot.Assets, *asset)
	}

	slos, err := c.listSLOs(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list SLOs: %w", err)
	}
	for _, slo := range slos {
		asset, err := c.sloToAsset(ctx, slo)
		if err != nil {
			return nil, fmt.Errorf("failed to convert SLO %s: %w", slo.ID, err)
		}
		snapshot.Assets = append(snapshot.Assets, *asset)
	}

	return snapshot, nil
}

// listMonitors pages through GET /api/v1/monitor until a short page.
func (c *Client) listMonitors(ctx context.Context) ([]Monitor, error) {
	var monitors []Monitor
	for page := 0; page < maxPages; page++ {
		q := url.Values{"page": {strconv.Itoa(page)}, "page_size": {strconv.Itoa(monitorPageSize)}}
		var batch []Monitor
		if err := c.getJSON(ctx, "/api/v1/monitor", q, &batch); err != nil {
			return nil, err
		}
		monitors = append(monitors, batch...)
		if len(batch) < monitorPageSize {
			return monitors, nil
		}
	}
	return nil, errTooManyPages("/api/v1/monitor")
}

// listDashboards pages through GET /api/v1/dashboard until a short page.
func (c *Client) listDashboards(ctx context.Context) ([]Dashboard, error) {
	var dashboards []Dashboard
	for start := 0; start < maxPages*dashboardPageSize; start += dashboardPageSize {
		q := url.Values{"count": {strconv.Itoa(dashboardPageSize)}, "start": {strconv.Itoa(start)}}
		var result struct {
			Dashboards []Dashboard `json:"dashboards"`
		}
		if err := c.getJSON(ctx, "/api/v1/dashboard", q, &result); err != nil {
			return nil, err
		}
		dashboards = append(dashboards, result.Dashboards...)
		if len(result.Dashboards) < dashboardPageSize {
			return dashboards, nil
		}
	}
	return nil, errTooManyPages("/api/v1/dashboard")
}

// listSLOs pages through GET /api/v1/slo until a short page.
func (c *Client) listSLOs(ctx context.Context) ([]SLO, error) {
	var slos []SLO
	for offset := 0; offset < maxPages*sloPageSize; offset += sloPageSize {
		q := url.Values{"limit": {strconv.Itoa(sloPageSize)}, "offset": {strconv.Itoa(offset)}}
		var result struct {
			Data []SLO `json:"data"`
		}
		if err := c.getJSON(ctx, "/api/v1/slo", q, &result); err != nil {
			return nil, err
		}
		slos = append(slos, result.Data...)
		if len(result.Data) < sloPageSize {
			return slos, nil
		}
	}
	return nil, errTooManyPages("/api/v1/slo")
}

// maxPages bounds every listing, so a server that never sends a short
// page cannot grow the snapshot without end; maxBody bounds one response.
var maxPages = 10000 // a variable so tests can lower it

const maxBody = 256 << 20

func errTooManyPages(path string) error {
	return fmt.Errorf("datadog: %s returned more than %d full pages; stopped", path, maxPages)
}

// APIError is a non-success response from the Datadog API.
type APIError struct {
	Status int
	Path   string
	Body   string // truncated
}

func (e *APIError) Error() string {
	return fmt.Sprintf("datadog API error: %s: %d %s: %s", e.Path, e.Status, http.StatusText(e.Status), e.Body)
}

// getJSON sends one GET and decodes the JSON body into v. A 429 is retried
// after the wait the rate-limit headers ask for.
func (c *Client) getJSON(ctx context.Context, path string, query url.Values, v any) error {
	u := c.baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return err
		}
		req.Header.Set("DD-API-KEY", c.apiKey)
		req.Header.Set("DD-APPLICATION-KEY", c.appKey)
		req.Header.Set("Accept", "application/json")

		resp, err := c.httpClient.Do(req)
		if err != nil {
			return err
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		if err == nil && len(body) > maxBody {
			err = fmt.Errorf("datadog: %s: response larger than %d MiB", path, maxBody>>20)
		}
		_ = resp.Body.Close()
		if err != nil {
			return err
		}

		switch {
		case resp.StatusCode == http.StatusOK:
			if err := json.Unmarshal(body, v); err != nil {
				return fmt.Errorf("datadog: decoding %s: %w", path, err)
			}
			return nil
		case resp.StatusCode == http.StatusTooManyRequests && attempt < maxRetries:
			if err := c.wait(ctx, rateLimitWait(resp.Header)); err != nil {
				return err
			}
		default:
			return &APIError{Status: resp.StatusCode, Path: path, Body: truncate(string(body), maxErrorBody)}
		}
	}
}

func (c *Client) wait(ctx context.Context, d time.Duration) error {
	if c.sleep != nil {
		return c.sleep(ctx, d)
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

// rateLimitWait reads X-RateLimit-Reset (seconds until the limit resets).
// A missing or bad header waits one second; the wait is capped at maxWait.
func rateLimitWait(h http.Header) time.Duration {
	secs, err := strconv.Atoi(strings.TrimSpace(h.Get("X-RateLimit-Reset")))
	if err != nil || secs < 1 {
		return time.Second
	}
	if d := time.Duration(secs) * time.Second; d < maxWait {
		return d
	}
	return maxWait
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// IsRateLimited reports whether err is a 429 that outlasted the retries.
func IsRateLimited(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusTooManyRequests
}

// Monitor is the part of a Datadog monitor the reader uses.
type Monitor struct {
	ID      int64           `json:"id"`
	Name    string          `json:"name"`
	Type    string          `json:"type"`
	Query   string          `json:"query"`
	Tags    []string        `json:"tags,omitempty"`
	Options *MonitorOptions `json:"options,omitempty"`
}

// MonitorOptions holds the monitor options the writer reads. Thresholds
// are pointers because every threshold is optional.
type MonitorOptions struct {
	Thresholds      *Thresholds `json:"thresholds,omitempty"`
	NotifyNoData    bool        `json:"notify_no_data,omitempty"`
	NoDataTimeframe *int        `json:"no_data_timeframe,omitempty"`
}

// Thresholds are a monitor's static thresholds.
type Thresholds struct {
	Critical         *float64 `json:"critical,omitempty"`
	CriticalRecovery *float64 `json:"critical_recovery,omitempty"`
	Warning          *float64 `json:"warning,omitempty"`
	WarningRecovery  *float64 `json:"warning_recovery,omitempty"`
}

// Dashboard is a Datadog dashboard. GET /api/v1/dashboard lists summaries
// without widgets; the reader then fetches GET /api/v1/dashboard/{id} for
// the widgets and template variables.
type Dashboard struct {
	ID                string             `json:"id"`
	Name              string             `json:"title"`
	Description       string             `json:"description,omitempty"`
	ReadOnly          bool               `json:"is_read_only"`
	LayoutType        string             `json:"layout_type,omitempty"`
	TemplateVariables []TemplateVariable `json:"template_variables,omitempty"`
	Widgets           []Widget           `json:"widgets,omitempty"`
}

// SLO is the part of a Datadog SLO the reader uses.
type SLO struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Type is metric, monitor or time_slice.
	Type string `json:"type"`
	// Query is set for metric SLOs.
	Query *struct {
		Numerator   string `json:"numerator"`
		Denominator string `json:"denominator"`
	} `json:"query,omitempty"`
	Tags []string `json:"tags,omitempty"`
	// MonitorIDs are the monitors a monitor SLO is computed from.
	MonitorIDs []int64 `json:"monitor_ids,omitempty"`
	Thresholds []struct {
		Target    float64  `json:"target"`
		Timeframe string   `json:"timeframe"`
		Warning   *float64 `json:"warning,omitempty"`
	} `json:"thresholds,omitempty"`
}

// BaseURL is the API base URL for a Datadog site (default datadoghq.com).
func BaseURL(site string) (string, error) {
	site = strings.TrimSpace(site)
	if site == "" {
		site = DefaultSite
	}
	if err := checkSite(site); err != nil {
		return "", err
	}
	return "https://api." + site, nil
}

// siteDomains are the domains Datadog sites live under. The API keys go
// to the site, so a site outside them (a typo, or a planted DD_SITE) is
// refused rather than sent the keys.
var siteDomains = []string{"datadoghq.com", "datadoghq.eu", "ddog-gov.com"}

func checkSite(site string) error {
	bad := fmt.Errorf("datadog: invalid site %q (want a Datadog site such as datadoghq.eu or us5.datadoghq.com)", site)
	for _, r := range site {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '.' && r != '-' {
			return bad
		}
	}
	for _, d := range siteDomains {
		if site == d || strings.HasSuffix(site, "."+d) {
			return nil
		}
	}
	return bad
}

// NoRedirect stops an API client from following redirects: Go forwards
// custom headers such as DD-API-KEY to the redirect target, and the
// Datadog API does not redirect.
func NoRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// WithEndpoint points the client at base, an API base URL such as a proxy
// in front of Datadog, and sends requests through hc when it is not nil.
// The caller checks base (see the CLI's --api-url). Links back to assets
// still use the site's web UI.
func (c *Client) WithEndpoint(base string, hc *http.Client) *Client {
	if base != "" {
		c.baseURL = strings.TrimRight(base, "/")
	}
	if hc != nil {
		c.httpClient = hc
	}
	return c
}
