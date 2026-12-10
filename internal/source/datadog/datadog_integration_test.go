//go:build integration
// +build integration

package datadog

import (
	"context"
	"os"
	"testing"

	"github.com/opsmastery/migration-kit/internal/ir"
)

// Integration test that requires actual Datadog credentials
// To run: go test -v -tags=integration ./internal/source/...
func TestIntegrationClientSnapshot(t *testing.T) {
	// Skip if credentials not provided
	apiKey := os.Getenv("DATADOG_API_KEY")
	appKey := os.Getenv("DATADOG_APP_KEY")

	if apiKey == "" || appKey == "" {
		t.Skip("DATADOG_API_KEY and DATADOG_APP_KEY environment variables required for integration test")
	}

	client, err := NewClientForSite(apiKey, appKey, os.Getenv("DD_SITE"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	snapshot, err := client.Snapshot(ctx)
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	// Basic validation
	if snapshot.Vendor != "datadog" {
		t.Errorf("Expected vendor 'datadog', got '%s'", snapshot.Vendor)
	}

	if len(snapshot.Assets) == 0 {
		t.Log("No assets found (this may be expected if the account is empty)")
	} else {
		t.Logf("Successfully extracted %d assets from Datadog", len(snapshot.Assets))

		if err := snapshot.Validate(); err != nil {
			t.Errorf("snapshot does not validate: %v", err)
		}
		// Every asset must be graded and explained (never translate silently).
		counts := map[string]int{}
		for _, asset := range snapshot.Assets {
			if err := asset.ValidateGraded(); err != nil {
				t.Errorf("asset %s: %v", asset.ID, err)
			}
			counts[string(asset.Kind)+"/"+string(asset.Grade)]++
		}
		// Counts and note codes only: no names, queries or values are logged.
		t.Logf("assets by kind/grade: %v", counts)
	}
}

func TestIntegrationMonitorToAsset(t *testing.T) {
	// Skip if credentials not provided
	apiKey := os.Getenv("DATADOG_API_KEY")
	appKey := os.Getenv("DATADOG_APP_KEY")

	if apiKey == "" || appKey == "" {
		t.Skip("DATADOG_API_KEY and DATADOG_APP_KEY environment variables required for integration test")
	}

	client := NewClient(apiKey, appKey)
	ctx := context.Background()

	// Test with a simple monitor structure
	monitor := Monitor{
		ID:    4242,
		Name:  "Integration Test Monitor",
		Type:  "metric alert",
		Query: "avg(last_1h):sum:system.cpu.user{host:host1} > 80",
	}

	asset, err := client.monitorToAsset(ctx, monitor)
	if err != nil {
		t.Fatalf("monitorToAsset failed: %v", err)
	}

	if asset.ID != "datadog-monitor-4242" {
		t.Errorf("Expected ID 'datadog-monitor-4242', got '%s'", asset.ID)
	}

	if asset.Kind != ir.KindMonitor {
		t.Errorf("Expected kind 'monitor', got '%s'", asset.Kind)
	}

	if asset.Title != "Integration Test Monitor" {
		t.Errorf("Expected title 'Integration Test Monitor', got '%s'", asset.Title)
	}

	if len(asset.Queries) != 1 {
		t.Errorf("Expected 1 query, got %d", len(asset.Queries))
	}
}
