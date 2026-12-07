package mapping

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLoad(t *testing.T) {
	// Test that we can load the example pack
	pack, err := loadPack(nil, "../mappings/datadog/host.yaml")
	assert.NoError(t, err)
	assert.NotNil(t, pack)
	
	// Check basic structure
	assert.Equal(t, "opsmk.dev/mapping/v1alpha1", pack.APIVersion)
	assert.Equal(t, "MappingPack", pack.Kind)
	assert.Equal(t, "datadog-host", pack.Metadata.Name)
	assert.Equal(t, "datadog", pack.Metadata.Vendor)
	
	// Check metrics
	assert.NotEmpty(t, pack.Metrics)
	assert.Len(t, pack.Metrics, 32)
	
	// Check first metric
	metric := pack.Metrics[0]
	assert.Equal(t, "system.cpu.user", metric.From)
	assert.Equal(t, "gauge", metric.FromType)
	assert.Equal(t, "system.cpu.utilization", metric.To)
	assert.Equal(t, "gauge", metric.ToType)
	assert.Equal(t, "1", metric.Unit)
	assert.Equal(t, 0.01, metric.Scale)
	
	// Check where clause
	assert.NotNil(t, metric.Where)
	assert.Equal(t, "user", metric.Where["cpu.mode"])
}

func TestSet(t *testing.T) {
	// Create a simple set and test lookup
	set := &Set{
		packs:   make(map[string]*Pack),
		entries: make(map[string]map[string]MetricEntry),
	}
	
	// Create a mock pack
	mockPack := &Pack{
		APIVersion: "opsmk.dev/mapping/v1alpha1",
		Kind:       "MappingPack",
		Metadata: Metadata{
			Name:        "test-pack",
			Vendor:      "datadog",
			Description: "Test pack",
			Sources: []Source{
				{ID: "test-source", Title: "Test Source", URL: "https://example.com"},
			},
		},
		Metrics: []MetricEntry{
			{
				From:      "test.metric",
				FromType:  "gauge",
				To:        "otel.test.metric",
				ToType:    "gauge",
				Unit:      "1",
				Scale:     1,
				Source:    "test-source",
				Note:      "Test note",
			},
		},
	}
	
	// Add the pack
	err := set.addPack(mockPack)
	assert.NoError(t, err)
	
	// Test lookup
	entry, found := set.Lookup("datadog", "test.metric")
	assert.True(t, found)
	assert.Equal(t, "test.metric", entry.From)
	assert.Equal(t, "otel.test.metric", entry.To)
	
	// Test non-existent lookup
	_, found = set.Lookup("datadog", "non.existent")
	assert.False(t, found)
}