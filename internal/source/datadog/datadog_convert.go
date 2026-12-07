// Package datadog reads dashboards, monitors and SLOs from Datadog.
package datadog

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/opsmastery/migration-kit/internal/ir"
)

// monitorToAsset converts a Datadog monitor to an IR asset.
func (c *Client) monitorToAsset(ctx context.Context, monitor Monitor) (*ir.Asset, error) {
	asset := &ir.Asset{
		ID:    fmt.Sprintf("datadog-monitor-%s", monitor.ID),
		Kind:  ir.KindMonitor,
		Title: monitor.Name,
		Origin: ir.Origin{
			Vendor: "datadog",
			ID:     monitor.ID,
			Name:   monitor.Name,
			URL:    fmt.Sprintf("https://app.datadoghq.com/monitors/%s", monitor.ID),
		},
		Queries: []ir.Query{
			{
				Language: "datadog-query",
				Text:     monitor.Query,
			},
		},
		Grade: ir.GradeManual, // Default to manual until we can parse the query
		Notes: []ir.Note{},
	}

	// Add raw data for debugging and future parsing
	raw, err := json.Marshal(monitor)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal monitor: %w", err)
	}
	asset.Raw = raw

	return asset, nil
}

// dashboardToAsset converts a Datadog dashboard to an IR asset.
func (c *Client) dashboardToAsset(ctx context.Context, dashboard Dashboard) (*ir.Asset, error) {
	asset := &ir.Asset{
		ID:    fmt.Sprintf("datadog-dashboard-%s", dashboard.ID),
		Kind:  ir.KindDashboard,
		Title: dashboard.Name,
		Origin: ir.Origin{
			Vendor: "datadog",
			ID:     dashboard.ID,
			Name:   dashboard.Name,
			URL:    fmt.Sprintf("https://app.datadoghq.com/dashboard/%s", dashboard.ID),
		},
		Queries: []ir.Query{},
		Grade:   ir.GradeManual, // Default to manual until we can parse the queries
		Notes:   []ir.Note{},
	}

	// Add widget queries if they exist
	for _, widget := range dashboard.Widgets {
		if widget.Query != "" {
			query := ir.Query{
				Language: "datadog-query",
				Text:     widget.Query,
			}

			// If this is a metric widget, we can identify the signal type
			if widget.Type == "metric" || widget.Type == "query_value" {
				query.Signal = ir.SignalMetrics
			}

			asset.Queries = append(asset.Queries, query)
		}
	}

	// Add raw data for debugging and future parsing
	raw, err := json.Marshal(dashboard)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal dashboard: %w", err)
	}
	asset.Raw = raw

	return asset, nil
}

// sloToAsset converts a Datadog SLO to an IR asset.
func (c *Client) sloToAsset(ctx context.Context, slo SLO) (*ir.Asset, error) {
	asset := &ir.Asset{
		ID:    fmt.Sprintf("datadog-slo-%s", slo.ID),
		Kind:  ir.KindSLO,
		Title: slo.Name,
		Origin: ir.Origin{
			Vendor: "datadog",
			ID:     slo.ID,
			Name:   slo.Name,
			URL:    fmt.Sprintf("https://app.datadoghq.com/slo/%s", slo.ID),
		},
		Queries: []ir.Query{},
		Grade:   ir.GradeManual, // Default to manual until we can parse the query
		Notes:   []ir.Note{},
	}

	// Add indicator query if it exists
	if slo.Indicator != nil && slo.Indicator.Query != "" {
		query := ir.Query{
			Language: "datadog-query",
			Text:     slo.Indicator.Query,
		}

		// Determine signal type based on indicator type
		switch slo.Indicator.Type {
		case "metric", "monitor":
			query.Signal = ir.SignalMetrics
		case "log":
			query.Signal = ir.SignalLogs
		}

		asset.Queries = append(asset.Queries, query)
	}

	// Add raw data for debugging and future parsing
	raw, err := json.Marshal(slo)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal SLO: %w", err)
	}
	asset.Raw = raw

	return asset, nil
}

// Test functions for the Datadog client
func (c *Client) TestListMonitors(ctx context.Context) ([]Monitor, error) {
	return c.listMonitors(ctx)
}

func (c *Client) TestListDashboards(ctx context.Context) ([]Dashboard, error) {
	return c.listDashboards(ctx)
}

func (c *Client) TestListSLOs(ctx context.Context) ([]SLO, error) {
	return c.listSLOs(ctx)
}
