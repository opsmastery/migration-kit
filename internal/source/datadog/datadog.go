// Package datadog reads dashboards, monitors and SLOs from Datadog.
package datadog

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
)

// Client is a Datadog API client for reading observability assets.
type Client struct {
	apiKey     string
	appKey     string
	baseURL    string
	httpClient *http.Client
}

// NewClient creates a new Datadog client.
func NewClient(apiKey, appKey string) *Client {
	return &Client{
		apiKey:     apiKey,
		appKey:     appKey,
		baseURL:    "https://api.datadoghq.com",
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}
}

// Snapshot reads all dashboards, monitors and SLOs from Datadog.
func (c *Client) Snapshot(ctx context.Context) (*ir.Snapshot, error) {
	snapshot := &ir.Snapshot{
		SchemaVersion: ir.SchemaVersion,
		Vendor:        "datadog",
		ExtractedAt:   time.Now().UTC(),
		Assets:        []ir.Asset{},
	}

	// Extract monitors
	monitors, err := c.listMonitors(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list monitors: %w", err)
	}

	for _, monitor := range monitors {
		asset, err := c.monitorToAsset(ctx, monitor)
		if err != nil {
			return nil, fmt.Errorf("failed to convert monitor %s: %w", monitor.ID, err)
		}
		snapshot.Assets = append(snapshot.Assets, *asset)
	}

	// Extract dashboards
	dashboards, err := c.listDashboards(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list dashboards: %w", err)
	}

	for _, dashboard := range dashboards {
		asset, err := c.dashboardToAsset(ctx, dashboard)
		if err != nil {
			return nil, fmt.Errorf("failed to convert dashboard %s: %w", dashboard.ID, err)
		}
		snapshot.Assets = append(snapshot.Assets, *asset)
	}

	// Extract SLOs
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

// listMonitors fetches all monitors from Datadog.
func (c *Client) listMonitors(ctx context.Context) ([]Monitor, error) {
	var monitors []Monitor
	page := 0
	limit := 100

	for {
		req, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s/api/v1/monitor?count=%d&page=%d", c.baseURL, limit, page), nil)
		if err != nil {
			return nil, err
		}

		req.Header.Set("DD-API-KEY", c.apiKey)
		req.Header.Set("DD-APPLICATION-KEY", c.appKey)

		resp, err := c.httpClient.Do(req)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			return nil, err
		}

		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("datadog API error: %s: %s", resp.Status, string(body))
		}

		var result struct {
			Monitors []Monitor `json:"monitors"`
		}

		if err := json.Unmarshal(body, &result); err != nil {
			return nil, err
		}

		monitors = append(monitors, result.Monitors...)

		// If we got less than the limit, we're done
		if len(result.Monitors) < limit {
			break
		}

		page++
	}

	return monitors, nil
}

// listDashboards fetches all dashboards from Datadog.
func (c *Client) listDashboards(ctx context.Context) ([]Dashboard, error) {
	var dashboards []Dashboard
	page := 0
	limit := 100

	for {
		req, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s/api/v1/dashboard?count=%d&page=%d", c.baseURL, limit, page), nil)
		if err != nil {
			return nil, err
		}

		req.Header.Set("DD-API-KEY", c.apiKey)
		req.Header.Set("DD-APPLICATION-KEY", c.appKey)

		resp, err := c.httpClient.Do(req)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			return nil, err
		}

		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("datadog API error: %s: %s", resp.Status, string(body))
		}

		var result struct {
			Dashboards []Dashboard `json:"dashboards"`
		}

		if err := json.Unmarshal(body, &result); err != nil {
			return nil, err
		}

		dashboards = append(dashboards, result.Dashboards...)

		// If we got less than the limit, we're done
		if len(result.Dashboards) < limit {
			break
		}

		page++
	}

	return dashboards, nil
}

// listSLOs fetches all SLOs from Datadog.
func (c *Client) listSLOs(ctx context.Context) ([]SLO, error) {
	var slos []SLO
	page := 0
	limit := 100

	for {
		req, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("%s/api/v1/slo?count=%d&page=%d", c.baseURL, limit, page), nil)
		if err != nil {
			return nil, err
		}

		req.Header.Set("DD-API-KEY", c.apiKey)
		req.Header.Set("DD-APPLICATION-KEY", c.appKey)

		resp, err := c.httpClient.Do(req)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			return nil, err
		}

		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("datadog API error: %s: %s", resp.Status, string(body))
		}

		var result struct {
			SLOs []SLO `json:"slos"`
		}

		if err := json.Unmarshal(body, &result); err != nil {
			return nil, err
		}

		slos = append(slos, result.SLOs...)

		// If we got less than the limit, we're done
		if len(result.SLOs) < limit {
			break
		}

		page++
	}

	return slos, nil
}

// Monitor represents a Datadog monitor.
type Monitor struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Query   string `json:"query"`
	Options *struct {
		Thresholds *struct {
			Warning  float64 `json:"warning,omitempty"`
			Critical float64 `json:"critical"`
		} `json:"thresholds,omitempty"`
		NotifyNoData    bool `json:"notify_no_data,omitempty"`
		NoDataTimeframe *int `json:"no_data_timeframe,omitempty"`
	} `json:"options,omitempty"`
	Deleted string `json:"deleted,omitempty"`
}

// Dashboard represents a Datadog dashboard.
type Dashboard struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	ReadOnly bool   `json:"readonly"`
	Widgets  []struct {
		Type  string `json:"type"`
		Query string `json:"query,omitempty"`
	} `json:"widgets,omitempty"`
}

// SLO represents a Datadog SLO.
type SLO struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Indicator *struct {
		Type  string `json:"type"`
		Query string `json:"query,omitempty"`
	} `json:"indicator,omitempty"`
	Thresholds []struct {
		Value      float64 `json:"value"`
		TimeWindow string  `json:"time_window"`
	} `json:"thresholds,omitempty"`
}
