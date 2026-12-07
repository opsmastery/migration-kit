package lang

import (
	"testing"

	"github.com/opsmastery/migration-kit/internal/ir"
)

func TestParseDatadogQuery(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		expected *ir.Expr
		wantErr  bool
	}{
		{
			name:  "simple metric",
			query: "sum:system.cpu.user{host:host1}",
			expected: &ir.Expr{
				Kind:  ir.ExprMetric,
				Name:  "system.cpu.user",
				Value: "sum:system.cpu.user{host:host1}",
				Labels: map[string]string{
					"host": "host1",
				},
			},
			wantErr: false,
		},
		{
			name:  "avg function with metric",
			query: "avg:sum:system.cpu.user{host:host1}",
			expected: &ir.Expr{
				Kind:   ir.ExprFunc,
				Name:   "avg",
				Value:  "avg:sum:system.cpu.user{host:host1}",
				Args:   []ir.Expr{{Kind: ir.ExprMetric, Name: "system.cpu.user", Value: "sum:system.cpu.user{host:host1}", Labels: map[string]string{"host": "host1"}}},
				Labels: map[string]string{},
			},
			wantErr: false,
		},
		{
			name:  "last_1h function",
			query: "last_1h:sum:system.cpu.user{host:host1}",
			expected: &ir.Expr{
				Kind:   ir.ExprFunc,
				Name:   "last_1h",
				Value:  "last_1h:sum:system.cpu.user{host:host1}",
				Args:   []ir.Expr{{Kind: ir.ExprMetric, Name: "system.cpu.user", Value: "sum:system.cpu.user{host:host1}", Labels: map[string]string{"host": "host1"}}},
				Labels: map[string]string{"time_window": "1h"},
			},
			wantErr: false,
		},
		{
			name:    "empty query",
			query:   "",
			wantErr: true,
		},
		{
			name:  "metric with multiple tags",
			query: "avg:last_1h:system.cpu.user{host:host1,env:prod,region:us-west}",
			expected: &ir.Expr{
				Kind:   ir.ExprFunc,
				Name:   "avg",
				Value:  "avg:last_1h:system.cpu.user{host:host1,env:prod,region:us-west}",
				Args:   []ir.Expr{{Kind: ir.ExprFunc, Name: "last_1h", Value: "last_1h:system.cpu.user{host:host1,env:prod,region:us-west}", Args: []ir.Expr{{Kind: ir.ExprMetric, Name: "system.cpu.user", Value: "system.cpu.user{host:host1,env:prod,region:us-west}", Labels: map[string]string{"host": "host1", "env": "prod", "region": "us-west"}}}, Labels: map[string]string{"time_window": "1h"}}},
				Labels: map[string]string{},
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := ParseDatadogQuery(tt.query)
			if (err != nil) != tt.wantErr {
				t.Errorf("ParseDatadogQuery() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			if tt.wantErr {
				return // We expect an error, so no further validation
			}

			if result == nil {
				t.Error("ParseDatadogQuery() returned nil")
				return
			}

			// Basic structure validation
			if result.Kind != tt.expected.Kind {
				t.Errorf("Expected kind %s, got %s", tt.expected.Kind, result.Kind)
			}

			if result.Name != tt.expected.Name {
				t.Errorf("Expected name %s, got %s", tt.expected.Name, result.Name)
			}

			if result.Value != tt.expected.Value {
				t.Errorf("Expected value %s, got %s", tt.expected.Value, result.Value)
			}
		})
	}
}

func TestExtractMetricAndTags(t *testing.T) {
	tests := []struct {
		name     string
		query    string
		expectedMetric string
		expectedTags map[string]string
	}{
		{
			name:           "simple metric",
			query:          "system.cpu.user{host:host1}",
			expectedMetric: "system.cpu.user",
			expectedTags:   map[string]string{"host": "host1"},
		},
		{
			name:           "metric with multiple tags",
			query:          "sum:system.cpu.user{host:host1,env:prod}",
			expectedMetric: "system.cpu.user",
			expectedTags:   map[string]string{"host": "host1", "env": "prod"},
		},
		{
			name:           "metric with no tags",
			query:          "system.cpu.user",
			expectedMetric: "system.cpu.user",
			expectedTags:   map[string]string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			metric, tags := extractMetricAndTags(tt.query)
			if metric != tt.expectedMetric {
				t.Errorf("Expected metric %s, got %s", tt.expectedMetric, metric)
			}
			
			for key, expectedValue := range tt.expectedTags {
				actualValue, exists := tags[key]
				if !exists {
					t.Errorf("Missing tag %s", key)
				} else if actualValue != expectedValue {
					t.Errorf("Expected tag %s=%s, got %s", key, expectedValue, actualValue)
				}
			}
			
			// Check that all expected tags are present
			for key, expectedValue := range tt.expectedTags {
				actualValue, exists := tags[key]
				if !exists {
					t.Errorf("Missing expected tag %s", key)
				} else if actualValue != expectedValue {
					t.Errorf("Expected tag %s=%s, got %s", key, expectedValue, actualValue)
				}
			}
		})
	}
}

func TestExtractTimeWindow(t *testing.T) {
	tests := []struct {
		name     string
		function string
		expected string
	}{
		{
			name:     "last_1h",
			function: "last_1h",
			expected: "1h",
		},
		{
			name:     "last_1d",
			function: "last_1d",
			expected: "1d",
		},
		{
			name:     "last_5m",
			function: "last_5m",
			expected: "5m",
		},
		{
			name:     "avg function",
			function: "avg",
			expected: "avg",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := extractTimeWindow(tt.function)
			if result != tt.expected {
				t.Errorf("Expected time window %s, got %s", tt.expected, result)
			}
		})
	}
}