// Package dynatrace reads Davis anomaly detectors, SLOs, Dashboards and
// Notebooks from a Dynatrace environment through the platform APIs.
//
// The reader is read-only: it only sends GET requests. Every response
// shape here was recorded from a SaaS trial tenant with a platform token
// on 2026-12-19 (Telemetry Value Tracker's ADR 0015, whose scrubbed
// captures are the fixtures in testdata/dynatrace):
//
//   - GET /platform/classic/environment-api/v2/settings/objects with
//     schemaIds=builtin:davis.anomaly-detectors returns {"items": [...],
//     "totalCount": n}; the detector's DQL is in value.analyzer.input[]
//     under the key "query".
//   - GET /platform/slo/v1/slos returns {"slos": [...], "totalCount": n};
//     the indicator is DQL in customSli.indicator.
//   - GET /platform/document/v1/documents returns {"documents": [...],
//     "totalCount": n}; GET .../documents/{id}/content returns the
//     document. A Dashboard holds DQL in tiles.<n>.query, a Notebook in
//     sections[].state.input.value.
//
// Only the first page of each list was seen on the tenant. Paging
// (nextPageKey, page-key) follows the public API reference.
//
// Not covered: the classic tier. The tenant has no classic dashboards API
// (404), no objects in the metric events schema and no classic token, so
// classic dashboards, metric events, classic SLOs and Managed clusters are
// not read. See docs/limitations.md.
package dynatrace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
)

// Vendor is the snapshot's vendor name and the prefix of every asset id.
const Vendor = "dynatrace"

const (
	settingsObjectsPath    = "/platform/classic/environment-api/v2/settings/objects"
	anomalyDetectorsSchema = "builtin:davis.anomaly-detectors"
	slosPath               = "/platform/slo/v1/slos"
	documentsPath          = "/platform/document/v1/documents"
	pageSize               = "500"

	// maxRetries is how many times one request is retried after a 429.
	maxRetries = 5
	// maxWait caps a single rate-limit wait, whatever the header says.
	maxWait = 60 * time.Second
	// maxErrorBody bounds how much of an error response is quoted.
	maxErrorBody = 512
	// maxBody bounds one response.
	maxBody = 64 << 20
)

// maxPages bounds every listing, so a server that always names a next
// page cannot grow the snapshot without end. A variable so tests can
// lower it.
var maxPages = 10000

// Client is a read-only client for one Dynatrace environment.
type Client struct {
	token      string
	baseURL    string
	httpClient *http.Client
	// sleep waits between rate-limited retries; tests replace it.
	sleep func(context.Context, time.Duration) error
}

// NewClient creates a client for an environment ID, the abc12345 in
// abc12345.apps.dynatrace.com, and a platform token.
func NewClient(environment, token string) (*Client, error) {
	base, err := BaseURL(environment)
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, errors.New("dynatrace: a platform token is required")
	}
	return &Client{
		token:      token,
		baseURL:    base,
		httpClient: &http.Client{Timeout: 30 * time.Second, CheckRedirect: NoRedirect},
	}, nil
}

// BaseURL is the platform API base URL of an environment. The token goes
// to that host, so anything that is not a bare environment ID (a URL, a
// host name, a typo with a dot) is refused rather than sent the token.
func BaseURL(environment string) (string, error) {
	env := strings.TrimSpace(environment)
	if len(env) < 3 || len(env) > 63 {
		return "", fmt.Errorf("dynatrace: invalid environment %q (the ID only, such as abc12345)", environment)
	}
	for _, r := range env {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return "", fmt.Errorf("dynatrace: invalid environment %q (lower-case letters and digits only, such as abc12345)", environment)
		}
	}
	return "https://" + env + ".apps.dynatrace.com", nil
}

// NoRedirect stops the client from following redirects: Go forwards the
// Authorization header to a redirect target on the same domain, and the
// platform API does not redirect.
func NoRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// WithEndpoint points the client at base, an API base URL such as a proxy
// in front of Dynatrace, and sends requests through hc when it is not nil.
// The caller checks base (see the CLI's --api-url).
func (c *Client) WithEndpoint(base string, hc *http.Client) *Client {
	if base != "" {
		c.baseURL = strings.TrimRight(base, "/")
	}
	if hc != nil {
		c.httpClient = hc
	}
	return c
}

// APIError is a non-success response from the Dynatrace API.
type APIError struct {
	Status int
	Path   string
	Body   string // truncated, with the token cut out
}

func (e *APIError) Error() string {
	return fmt.Sprintf("dynatrace API error: %s: %d %s: %s", e.Path, e.Status, http.StatusText(e.Status), e.Body)
}

// redact cuts the token out of s. A server that echoes a request, or a
// transport error that quotes one, must not put the token in an error.
func (c *Client) redact(s string) string {
	if c.token == "" {
		return s
	}
	return strings.ReplaceAll(s, c.token, "[redacted]")
}

// getJSON sends one GET and decodes the JSON body into v. It is the only
// place a request is built, and it builds nothing but a GET. A 429 is
// retried after the wait Retry-After asks for.
func (c *Client) getJSON(ctx context.Context, path string, query url.Values, v any) error {
	u := c.baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return fmt.Errorf("dynatrace: %s: %s", path, c.redact(err.Error()))
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("Accept", "application/json")

		resp, err := c.httpClient.Do(req)
		if err != nil {
			if ue, ok := errors.AsType[*url.Error](err); ok {
				err = ue.Err // the wrapper repeats the full URL
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return fmt.Errorf("dynatrace: %s: %s", path, c.redact(err.Error()))
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		if err == nil && len(body) > maxBody {
			err = fmt.Errorf("response larger than %d MiB", maxBody>>20)
		}
		_ = resp.Body.Close()
		if err != nil {
			return fmt.Errorf("dynatrace: %s: %s", path, c.redact(err.Error()))
		}

		switch {
		case resp.StatusCode == http.StatusOK:
			if err := json.Unmarshal(body, v); err != nil {
				return fmt.Errorf("dynatrace: decoding %s: %w", path, err)
			}
			return nil
		case resp.StatusCode == http.StatusTooManyRequests && attempt < maxRetries:
			if err := c.wait(ctx, retryAfter(resp.Header)); err != nil {
				return err
			}
		default:
			return &APIError{Status: resp.StatusCode, Path: path, Body: c.redact(truncate(errorMessage(body), maxErrorBody))}
		}
	}
}

// errorMessage pulls the message out of Dynatrace's error envelope,
// {"error":{"code":403,"message":"..."}}, and returns the body unchanged
// when it is something else.
func errorMessage(body []byte) string {
	var e struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error.Message != "" {
		return e.Error.Message
	}
	return string(body)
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

// retryAfter reads Retry-After as seconds. A missing or bad header waits
// one second; the wait is capped at maxWait.
func retryAfter(h http.Header) time.Duration {
	secs, err := strconv.Atoi(strings.TrimSpace(h.Get("Retry-After")))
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
	return s[:n] + "..."
}

// list reads every page of a list endpoint whose answer is
// {"<field>": [...], "totalCount": n, "nextPageKey": "..."}. The first
// request carries first; later ones carry only the page key under
// keyParam, as the API reference asks. It fails unless it ends up with
// totalCount items: a short list would hide assets.
func (c *Client) list(ctx context.Context, path, field, keyParam string, first url.Values, each func(item json.RawMessage) error) error {
	q := first
	seen := 0
	for n := 0; ; n++ {
		if n >= maxPages {
			return fmt.Errorf("dynatrace: %s returned more than %d pages; stopped", path, maxPages)
		}
		var page map[string]json.RawMessage
		if err := c.getJSON(ctx, path, q, &page); err != nil {
			return err
		}
		raw, ok := page[field]
		if !ok {
			return fmt.Errorf("dynatrace: %s: the answer has no %q list", path, field)
		}
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return fmt.Errorf("dynatrace: decoding %s: %s: %w", path, field, err)
		}
		for _, it := range items {
			if err := each(it); err != nil {
				return err
			}
		}
		seen += len(items)
		var next string
		if raw, ok := page["nextPageKey"]; ok {
			_ = json.Unmarshal(raw, &next) // null leaves it empty
		}
		if next == "" {
			var total *int
			if raw, ok := page["totalCount"]; ok {
				if err := json.Unmarshal(raw, &total); err != nil {
					return fmt.Errorf("dynatrace: decoding %s: totalCount: %w", path, err)
				}
			}
			if total != nil && *total != seen {
				return fmt.Errorf("dynatrace: %s: read %d of %d %s", path, seen, *total, field)
			}
			return nil
		}
		if len(items) == 0 {
			return fmt.Errorf("dynatrace: %s: an empty page names a next page", path)
		}
		q = url.Values{keyParam: {next}}
	}
}

// Detector is the part of a Davis anomaly detector the reader keeps.
type Detector struct {
	ObjectID string        `json:"objectId"`
	Value    DetectorValue `json:"value"`
}

// DetectorValue is the settings object's value.
type DetectorValue struct {
	Enabled     *bool  `json:"enabled,omitempty"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Analyzer    struct {
		Name  string     `json:"name"`
		Input []KeyValue `json:"input"`
	} `json:"analyzer"`
	EventTemplate struct {
		Properties []KeyValue `json:"properties,omitempty"`
	} `json:"eventTemplate"`
}

// KeyValue is one entry of a detector's analyzer input or event template.
type KeyValue struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// SLO is the part of a platform SLO the reader keeps.
type SLO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Criteria    []struct {
		Target        float64  `json:"target"`
		Warning       *float64 `json:"warning,omitempty"`
		TimeframeFrom string   `json:"timeframeFrom"`
		TimeframeTo   string   `json:"timeframeTo,omitempty"`
	} `json:"criteria,omitempty"`
	CustomSLI *struct {
		Indicator string `json:"indicator"`
	} `json:"customSli,omitempty"`
}

// Document is one entry of the document list.
type Document struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Type        string  `json:"type"`
	IsPrivate   bool    `json:"isPrivate"`
	Version     int     `json:"version,omitempty"`
	OriginAppID *string `json:"originAppId,omitempty"`
}

// readyMade reports whether a Dynatrace app shipped the document. Such a
// document belongs to the app, not to the customer.
func (d Document) readyMade() bool { return d.OriginAppID != nil && *d.OriginAppID != "" }

// The groups of documents Extract counts in the snapshot's LeftOut.
const (
	LeftOutOtherDocuments = "other documents"
	LeftOutReadyMade      = "ready-made documents"
)

// NotRead names what this reader never reads: the classic tier. opsmk
// assess lists it, so a count is never taken for the whole estate.
var NotRead = []string{"classic dashboards", "metric events", "classic SLOs", "Managed clusters"}

// Result is what one extraction read.
type Result struct {
	Snapshot *ir.Snapshot
	// ReadyMade counts the Dashboards and Notebooks a Dynatrace app
	// shipped (the list entry has an originAppId). They are not extracted.
	ReadyMade int
	// OtherDocuments counts documents of a type other than dashboard or
	// notebook. They are not extracted.
	OtherDocuments int
}

// Extract reads the anomaly detectors, the tenant's own Dashboards and
// Notebooks, and the SLOs. Any failure fails the whole read: a snapshot
// is complete or it is not written.
func (c *Client) Extract(ctx context.Context) (*Result, error) {
	res := &Result{Snapshot: &ir.Snapshot{
		SchemaVersion: ir.SchemaVersion,
		Vendor:        Vendor,
		ExtractedAt:   time.Now().UTC(),
		Assets:        []ir.Asset{},
		// None of the recorded shapes refers to another asset: a detector,
		// an SLO, a tile and a section each hold their own DQL. So there is
		// nothing to record, and prune need not warn.
		DependenciesRecorded: true,
	}}

	detectors, err := c.listDetectors(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list anomaly detectors: %w", err)
	}
	for _, d := range detectors {
		asset, err := detectorToAsset(d)
		if err != nil {
			return nil, fmt.Errorf("failed to convert anomaly detector %q: %w", d.Value.Title, err)
		}
		res.Snapshot.Assets = append(res.Snapshot.Assets, *asset)
	}

	docs, err := c.listDocuments(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list documents: %w", err)
	}
	for _, d := range docs {
		switch {
		case d.Type != "dashboard" && d.Type != "notebook":
			res.OtherDocuments++
			continue
		case d.readyMade():
			res.ReadyMade++
			continue
		}
		var content json.RawMessage
		if err := c.getJSON(ctx, documentsPath+"/"+url.PathEscape(d.ID)+"/content", nil, &content); err != nil {
			return nil, fmt.Errorf("failed to read %s %q (%s): %w", d.Type, d.Name, d.ID, err)
		}
		asset, err := documentToAsset(d, content)
		if err != nil {
			return nil, fmt.Errorf("failed to convert %s %q (%s): %w", d.Type, d.Name, d.ID, err)
		}
		res.Snapshot.Assets = append(res.Snapshot.Assets, *asset)
	}

	slos, err := c.listSLOs(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list SLOs: %w", err)
	}
	for _, s := range slos {
		asset, err := sloToAsset(s)
		if err != nil {
			return nil, fmt.Errorf("failed to convert SLO %q: %w", s.Name, err)
		}
		res.Snapshot.Assets = append(res.Snapshot.Assets, *asset)
	}
	// Recorded in the snapshot so opsmk assess can report them without
	// reading the tenant again. Both are written even at zero, so a
	// snapshot with no leftOut is known to predate the count. Sorted by
	// What.
	res.Snapshot.LeftOut = []ir.LeftOut{
		{What: LeftOutOtherDocuments, Count: res.OtherDocuments, Reason: "neither a Dashboard nor a Notebook"},
		{What: LeftOutReadyMade, Count: res.ReadyMade, Reason: "a Dynatrace app shipped them, they are not the tenant's own"},
	}
	return res, nil
}

func (c *Client) listDetectors(ctx context.Context) ([]Detector, error) {
	var out []Detector
	first := url.Values{"schemaIds": {anomalyDetectorsSchema}, "pageSize": {pageSize}, "fields": {"objectId,value"}}
	err := c.list(ctx, settingsObjectsPath, "items", "nextPageKey", first, func(item json.RawMessage) error {
		var d Detector
		if err := json.Unmarshal(item, &d); err != nil {
			return fmt.Errorf("dynatrace: decoding an anomaly detector: %w", err)
		}
		if d.ObjectID == "" {
			return errors.New("dynatrace: an anomaly detector has no objectId")
		}
		out = append(out, d)
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].ObjectID < out[j].ObjectID })
	return out, err
}

func (c *Client) listSLOs(ctx context.Context) ([]SLO, error) {
	var out []SLO
	err := c.list(ctx, slosPath, "slos", "page-key", url.Values{"page-size": {pageSize}}, func(item json.RawMessage) error {
		var s SLO
		if err := json.Unmarshal(item, &s); err != nil {
			return fmt.Errorf("dynatrace: decoding an SLO: %w", err)
		}
		if s.ID == "" {
			return errors.New("dynatrace: an SLO has no id")
		}
		out = append(out, s)
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, err
}

func (c *Client) listDocuments(ctx context.Context) ([]Document, error) {
	var out []Document
	err := c.list(ctx, documentsPath, "documents", "page-key", url.Values{"page-size": {pageSize}}, func(item json.RawMessage) error {
		var d Document
		if err := json.Unmarshal(item, &d); err != nil {
			return fmt.Errorf("dynatrace: decoding a document: %w", err)
		}
		if d.ID == "" {
			return errors.New("dynatrace: a document has no id")
		}
		out = append(out, d)
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].Type != out[j].Type {
			return out[i].Type < out[j].Type
		}
		return out[i].ID < out[j].ID
	})
	return out, err
}
