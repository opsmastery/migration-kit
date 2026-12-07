package datadog

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/opsmastery/migration-kit/internal/ir"
)

func TestClientSnapshot(t *testing.T) {
	// Create a mock server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Check authentication headers
		if r.Header.Get("DD-API-KEY") != "test-api-key" || r.Header.Get("DD-APPLICATION-KEY") != "test-app-key" {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		// Handle different endpoints based on the path
		switch {
		case strings.Contains(r.URL.Path, "/api/v1/monitor"):
			// Mock monitors response
			mockMonitors := []Monitor{
				{
					ID:    "12345",
					Name:  "Test Monitor",
					Type:  "metric alert",
					Query: "avg(last_1h):sum:system.cpu.user{host:host1} > 80",
				},
			}

			response := map[string]interface{}{
				"monitors": mockMonitors,
			}

			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(response)

		case strings.Contains(r.URL.Path, "/api/v1/dashboard"):
			// Mock dashboards response
			mockDashboards := []Dashboard{
				{
					ID:   "67890",
					Name: "Test Dashboard",
					Widgets: []struct {
						Type  string `json:"type"`
						Query string `json:"query,omitempty"`
					}{
						{Type: "metric", Query: "avg(last_1h):sum:system.cpu.user{host:host1}"},
					},
				},
			}

			response := map[string]interface{}{
				"dashboards": mockDashboards,
			}

			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(response)

		case strings.Contains(r.URL.Path, "/api/v1/slo"):
			// Mock SLOs response
			mockSLOs := []SLO{
				{
					ID:   "54321",
					Name: "Test SLO",
					Indicator: &struct {
						Type  string `json:"type"`
						Query string `json:"query,omitempty"`
					}{
						Type:  "metric",
						Query: "avg(last_1h):sum:system.cpu.user{host:host1} > 80",
					},
				},
			}

			response := map[string]interface{}{
				"slos": mockSLOs,
			}

			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(response)

		default:
			http.Error(w, "Not found", http.StatusNotFound)
		}
	}))
	defer server.Close()

	// Create client with mock server
	client := &Client{
		apiKey:     "test-api-key",
		appKey:     "test-app-key",
		baseURL:    server.URL,
		httpClient: &http.Client{},
	}

	ctx := context.Background()

	// Test snapshot
	snapshot, err := client.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	// Validate snapshot structure
	if snapshot.Vendor != "datadog" {
		t.Errorf("Expected vendor 'datadog', got '%s'", snapshot.Vendor)
	}

	if len(snapshot.Assets) < 3 {
		t.Errorf("Expected at least 3 assets, got %d", len(snapshot.Assets))
	}

	// Check that we have monitors, dashboards and SLOs
	hasMonitor := false
	hasDashboard := false
	hasSLO := false

	for _, asset := range snapshot.Assets {
		switch asset.Kind {
		case ir.KindMonitor:
			hasMonitor = true
			if asset.Title != "Test Monitor" {
				t.Errorf("Expected monitor title 'Test Monitor', got '%s'", asset.Title)
			}
		case ir.KindDashboard:
			hasDashboard = true
			if asset.Title != "Test Dashboard" {
				t.Errorf("Expected dashboard title 'Test Dashboard', got '%s'", asset.Title)
			}
		case ir.KindSLO:
			hasSLO = true
			if asset.Title != "Test SLO" {
				t.Errorf("Expected SLO title 'Test SLO', got '%s'", asset.Title)
			}
		}
	}

	if !hasMonitor {
		t.Error("Expected to find a monitor")
	}

	if !hasDashboard {
		t.Error("Expected to find a dashboard")
	}

	if !hasSLO {
		t.Error("Expected to find an SLO")
	}
}

func TestMonitorToAsset(t *testing.T) {
	client := &Client{}

	monitor := Monitor{
		ID:    "12345",
		Name:  "Test Monitor",
		Type:  "metric alert",
		Query: "avg(last_1h):sum:system.cpu.user{host:host1} > 80",
	}

	ctx := context.Background()
	asset, err := client.monitorToAsset(ctx, monitor)
	if err != nil {
		t.Fatalf("monitorToAsset failed: %v", err)
	}

	if asset.ID != "datadog-monitor-12345" {
		t.Errorf("Expected ID 'datadog-monitor-12345', got '%s'", asset.ID)
	}

	if asset.Kind != ir.KindMonitor {
		t.Errorf("Expected kind 'monitor', got '%s'", asset.Kind)
	}

	if asset.Title != "Test Monitor" {
		t.Errorf("Expected title 'Test Monitor', got '%s'", asset.Title)
	}

	if len(asset.Queries) != 1 {
		t.Errorf("Expected 1 query, got %d", len(asset.Queries))
	}

	if asset.Queries[0].Text != "avg(last_1h):sum:system.cpu.user{host:host1} > 80" {
		t.Errorf("Expected query 'avg(last_1h):sum:system.cpu.user{host:host1} > 80', got '%s'", asset.Queries[0].Text)
	}

	assertParsed(t, asset)
}

func TestDashboardToAsset(t *testing.T) {
	client := &Client{}

	dashboard := Dashboard{
		ID:   "67890",
		Name: "Test Dashboard",
		Widgets: []struct {
			Type  string `json:"type"`
			Query string `json:"query,omitempty"`
		}{
			{Type: "metric", Query: "avg(last_1h):sum:system.cpu.user{host:host1}"},
		},
	}

	ctx := context.Background()
	asset, err := client.dashboardToAsset(ctx, dashboard)
	if err != nil {
		t.Fatalf("dashboardToAsset failed: %v", err)
	}

	if asset.ID != "datadog-dashboard-67890" {
		t.Errorf("Expected ID 'datadog-dashboard-67890', got '%s'", asset.ID)
	}

	if asset.Kind != ir.KindDashboard {
		t.Errorf("Expected kind 'dashboard', got '%s'", asset.Kind)
	}

	if asset.Title != "Test Dashboard" {
		t.Errorf("Expected title 'Test Dashboard', got '%s'", asset.Title)
	}

	if len(asset.Queries) != 1 {
		t.Errorf("Expected 1 query, got %d", len(asset.Queries))
	}

	if asset.Queries[0].Text != "avg(last_1h):sum:system.cpu.user{host:host1}" {
		t.Errorf("Expected query 'avg(last_1h):sum:system.cpu.user{host:host1}', got '%s'", asset.Queries[0].Text)
	}

	assertParsed(t, asset)
}

func TestSLOToAsset(t *testing.T) {
	client := &Client{}

	slo := SLO{
		ID:   "54321",
		Name: "Test SLO",
		Indicator: &struct {
			Type  string `json:"type"`
			Query string `json:"query,omitempty"`
		}{
			Type:  "metric",
			Query: "avg(last_1h):sum:system.cpu.user{host:host1} > 80",
		},
	}

	ctx := context.Background()
	asset, err := client.sloToAsset(ctx, slo)
	if err != nil {
		t.Fatalf("sloToAsset failed: %v", err)
	}

	if asset.ID != "datadog-slo-54321" {
		t.Errorf("Expected ID 'datadog-slo-54321', got '%s'", asset.ID)
	}

	if asset.Kind != ir.KindSLO {
		t.Errorf("Expected kind 'slo', got '%s'", asset.Kind)
	}

	if asset.Title != "Test SLO" {
		t.Errorf("Expected title 'Test SLO', got '%s'", asset.Title)
	}

	if len(asset.Queries) != 1 {
		t.Errorf("Expected 1 query, got %d", len(asset.Queries))
	}

	if asset.Queries[0].Text != "avg(last_1h):sum:system.cpu.user{host:host1} > 80" {
		t.Errorf("Expected query 'avg(last_1h):sum:system.cpu.user{host:host1} > 80', got '%s'", asset.Queries[0].Text)
	}

	assertParsed(t, asset)
}

// assertParsed checks an asset whose queries all parsed: approximate, every
// query has an Expr and a metrics signal, and the grade passes ValidateGraded.
func assertParsed(t *testing.T, asset *ir.Asset) {
	t.Helper()
	if asset.Grade != ir.GradeApproximate {
		t.Errorf("grade = %q, want approximate (notes: %+v)", asset.Grade, asset.Notes)
	}
	for i, q := range asset.Queries {
		if q.Expr == nil {
			t.Errorf("query %d has no parsed Expr", i)
		}
		if q.Signal != ir.SignalMetrics {
			t.Errorf("query %d signal = %q, want metrics", i, q.Signal)
		}
	}
	if err := asset.ValidateGraded(); err != nil {
		t.Errorf("ValidateGraded: %v", err)
	}
}

func TestGradingStaysManual(t *testing.T) {
	c := &Client{}
	ctx := context.Background()
	type widget = struct {
		Type  string `json:"type"`
		Query string `json:"query,omitempty"`
	}

	monitorBad, _ := c.monitorToAsset(ctx, Monitor{ID: "1", Type: "metric alert", Query: "avg(last_5m):sum:a{!env:prod} > 1"})
	monitorEmpty, _ := c.monitorToAsset(ctx, Monitor{ID: "2", Type: "metric alert"})
	monitorLogs, _ := c.monitorToAsset(ctx, Monitor{ID: "3", Type: "log alert", Query: `logs("status:error").index("*").rollup("count").last("5m") > 1`})
	dashMixed, _ := c.dashboardToAsset(ctx, Dashboard{ID: "4", Widgets: []widget{
		{Type: "timeseries", Query: "sum:a{*}"},
		{Type: "timeseries", Query: "frobnicate(sum:b{*})"},
	}})
	sloLogs, _ := c.sloToAsset(ctx, SLO{ID: "5", Indicator: &struct {
		Type  string `json:"type"`
		Query string `json:"query,omitempty"`
	}{Type: "log", Query: "status:error"}})

	tests := []struct {
		name     string
		asset    *ir.Asset
		wantNote string
	}{
		{"unparseable monitor", monitorBad, noteParseError},
		{"monitor without query", monitorEmpty, noteNoQuery},
		{"log monitor", monitorLogs, noteNotMetric},
		{"dashboard with one bad widget", dashMixed, noteParseError},
		{"log SLO", sloLogs, noteNotMetric},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.asset.Grade != ir.GradeManual {
				t.Errorf("grade = %q, want manual", tt.asset.Grade)
			}
			found := false
			for _, n := range tt.asset.Notes {
				found = found || n.Code == tt.wantNote
			}
			if !found {
				t.Errorf("notes %+v, want a %s note", tt.asset.Notes, tt.wantNote)
			}
			if err := tt.asset.ValidateGraded(); err != nil {
				t.Errorf("ValidateGraded: %v", err)
			}
		})
	}

	if sloLogs.Queries[0].Signal != ir.SignalLogs {
		t.Errorf("log SLO signal = %q, want logs", sloLogs.Queries[0].Signal)
	}
	if dashMixed.Queries[0].Expr == nil || dashMixed.Queries[1].Expr != nil {
		t.Error("dashboard: want the good widget parsed and the bad one left without an Expr")
	}
}
