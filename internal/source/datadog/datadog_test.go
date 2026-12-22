package datadog

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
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
			// The real endpoint returns a bare array with integer ids.
			mockMonitors := []Monitor{
				{
					ID:    12345,
					Name:  "Test Monitor",
					Type:  "metric alert",
					Query: "avg(last_1h):sum:system.cpu.user{host:host1} > 80",
				},
			}

			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(mockMonitors)

		case r.URL.Path == "/api/v1/dashboard/67890":
			// The detail endpoint carries the widgets.
			_ = json.NewEncoder(w).Encode(Dashboard{ID: "67890", Name: "Test Dashboard", LayoutType: "ordered",
				Widgets: []Widget{tsWidget("sum:system.cpu.user{host:host1}")}})

		case r.URL.Path == "/api/v1/dashboard":
			// The list endpoint returns summaries without widgets.
			response := map[string]interface{}{
				"dashboards": []map[string]string{{"id": "67890", "title": "Test Dashboard"}},
			}

			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(response)

		case strings.Contains(r.URL.Path, "/api/v1/slo"):
			// Mock SLOs response
			mockSLOs := []SLO{metricSLO("54321", "Test SLO")}

			response := map[string]interface{}{
				"data": mockSLOs,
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
		ID:    12345,
		Tags:  []string{"team:platform", "env:prod"},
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

	if want := []string{"team:platform", "env:prod"}; !reflect.DeepEqual(asset.Origin.Tags, want) {
		t.Errorf("tags = %v, want %v", asset.Origin.Tags, want)
	}

	assertParsed(t, asset)
}

func TestDashboardToAsset(t *testing.T) {
	client := &Client{}

	dashboard := Dashboard{
		ID:      "67890",
		Name:    "Test Dashboard",
		Widgets: []Widget{tsWidget("sum:system.cpu.user{host:host1}")},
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

	if asset.Queries[0].Text != "sum:system.cpu.user{host:host1}" {
		t.Errorf("Expected query 'sum:system.cpu.user{host:host1}', got '%s'", asset.Queries[0].Text)
	}
	if len(asset.Panels) != 1 || asset.Panels[0].Type != ir.PanelTimeseries || asset.Panels[0].Queries[0].Name != "q1" {
		t.Errorf("panels = %+v", asset.Panels)
	}

	assertParsed(t, asset)
}

func TestSLOToAsset(t *testing.T) {
	client := &Client{}

	slo := metricSLO("54321", "Test SLO")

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

	// A metric SLO carries its numerator and denominator as two queries.
	if len(asset.Queries) != 2 {
		t.Fatalf("Expected 2 queries, got %d", len(asset.Queries))
	}
	if asset.Queries[0].Text != sloGood || asset.Queries[1].Text != sloTotal {
		t.Errorf("queries = %q, %q; want numerator then denominator", asset.Queries[0].Text, asset.Queries[1].Text)
	}

	assertParsed(t, asset)
}

const (
	sloGood  = "sum:http.requests{status:ok}.as_count()"
	sloTotal = "sum:http.requests{*}.as_count()"
)

// metricSLO is a metric SLO shaped like the API's list response.
func metricSLO(id, name string) SLO {
	s := SLO{ID: id, Name: name, Type: "metric"}
	s.Query = &struct {
		Numerator   string `json:"numerator"`
		Denominator string `json:"denominator"`
	}{Numerator: sloGood, Denominator: sloTotal}
	return s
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

	monitorBad, _ := c.monitorToAsset(ctx, Monitor{ID: 1, Type: "metric alert", Query: "avg(last_5m):sum:a{env:prod OR env:dev} > 1"})
	monitorEmpty, _ := c.monitorToAsset(ctx, Monitor{ID: 2, Type: "metric alert"})
	// A log monitor whose search does not parse, and an APM monitor (its
	// signal is traces, but its query is not trace-analytics(...)).
	monitorLogsBad, _ := c.monitorToAsset(ctx, Monitor{ID: 3, Type: "log alert", Query: `logs("status:(error").index("*").rollup("count").last("5m") > 1`})
	monitorAPM, _ := c.monitorToAsset(ctx, Monitor{ID: 6, Type: "apm alert", Query: "avg(last_5m):avg:trace.http.request.duration{service:web} > 1"})
	dashMixed, _ := c.dashboardToAsset(ctx, Dashboard{ID: "4", Widgets: []Widget{
		tsWidget("sum:a{*}"), tsWidget("frobnicate(sum:b{*})"),
	}})
	// The API has no log SLO type (only metric, monitor, time_slice); a
	// monitor-based SLO has no metric query and stays manual.
	sloMonitor, _ := c.sloToAsset(ctx, SLO{ID: "5", Type: "monitor"})

	tests := []struct {
		name     string
		asset    *ir.Asset
		wantNote string
	}{
		{"unparseable monitor", monitorBad, noteParseError},
		{"monitor without query", monitorEmpty, noteNoQuery},
		{"log monitor that does not parse", monitorLogsBad, noteParseError},
		{"apm monitor", monitorAPM, noteNotMetric},
		{"dashboard with one bad widget", dashMixed, noteParseError},
		{"monitor SLO", sloMonitor, noteSLOType},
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

	if dashMixed.Queries[0].Expr == nil || dashMixed.Queries[1].Expr != nil {
		t.Error("dashboard: want the good widget parsed and the bad one left without an Expr")
	}
}

// tsWidget is a classic timeseries widget with one request.
func tsWidget(q string) Widget {
	return Widget{Definition: WidgetDefinition{Type: "timeseries", Requests: json.RawMessage(`[{"q":` + strconvQuote(q) + `}]`)}}
}

func strconvQuote(s string) string { b, _ := json.Marshal(s); return string(b) }

// Log and trace-analytics monitor queries that parse are graded like metric
// queries: approximate until a writer translates them.
func TestEventMonitorsParse(t *testing.T) {
	c := &Client{}
	for _, m := range []Monitor{
		{ID: 1, Type: "log alert", Query: `logs("service:checkout status:error").index("*").rollup("count").by("service").last("5m") > 100`},
		{ID: 2, Type: "trace-analytics alert", Query: `trace-analytics("service:ad @duration:>2s").rollup("count").last("5m") > 20`},
	} {
		a, err := c.monitorToAsset(context.Background(), m)
		if err != nil {
			t.Fatal(err)
		}
		if a.Grade != ir.GradeApproximate || len(a.Notes) != 1 || a.Notes[0].Code != noteParsedPartial {
			t.Errorf("%s: grade %s, notes %+v; want approximate with %s", m.Type, a.Grade, a.Notes, noteParsedPartial)
		}
		if a.Queries[0].Expr != nil {
			t.Errorf("%s: an event query has no metric expression tree", m.Type)
		}
	}
}
