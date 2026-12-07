// Package lang holds hand-written query parsers for various observability formats.
package lang

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/opsmastery/migration-kit/internal/ir"
)

// ParseDatadogQuery parses a Datadog query string and returns an IR expression tree.
func ParseDatadogQuery(query string) (*ir.Expr, error) {
	if query == "" {
		return nil, fmt.Errorf("empty query")
	}

	// Remove any leading/trailing whitespace
	query = strings.TrimSpace(query)

	// Handle different query patterns
	parts := strings.SplitN(query, ":", 2)
	if len(parts) < 2 {
		// Simple metric query without function prefix
		return parseSimpleMetric(query)
	}

	function := strings.ToLower(strings.TrimSpace(parts[0]))
	metricQuery := strings.TrimSpace(parts[1])

	switch function {
	case "avg", "sum", "min", "max", "count", "rate", "percpu", "stddev", "abs", "derivative":
		return parseFunctionQuery(function, metricQuery)
	case "last", "last_1m", "last_5m", "last_10m", "last_1h", "last_6h", "last_12h", "last_1d":
		return parseLastQuery(function, metricQuery)
	case "change", "delta", "percentile", "median", "p95", "p99":
		return parseFunctionQuery(function, metricQuery)
	default:
		// Try to parse as a simple metric with function
		return parseFunctionQuery(function, metricQuery)
	}
}

// parseSimpleMetric handles queries like "sum:system.cpu.user{host:host1}"
func parseSimpleMetric(query string) (*ir.Expr, error) {
	// Extract the metric name and tags
	metricName, tags := extractMetricAndTags(query)
	
	if metricName == "" {
		return nil, fmt.Errorf("invalid metric format")
	}

	expr := &ir.Expr{
		Kind:  ir.ExprMetric,
		Name:  metricName,
		Value: query,
		Labels: make(map[string]string),
	}

	// Parse tags
	for key, value := range tags {
		expr.Labels[key] = value
	}

	return expr, nil
}

// parseFunctionQuery handles queries with functions like "avg:sum:system.cpu.user{host:host1}"
func parseFunctionQuery(function string, metricQuery string) (*ir.Expr, error) {
	// Parse the inner query
	var innerExpr *ir.Expr
	var err error
	
	// Check if there's a nested function or just a simple metric
	if strings.Contains(metricQuery, ":") && !isTimeWindow(metricQuery) {
		// This might be a nested function
		innerExpr, err = ParseDatadogQuery(metricQuery)
		if err != nil {
			// If parsing fails, treat as simple metric
			innerExpr, err = parseSimpleMetric(metricQuery)
			if err != nil {
				return nil, fmt.Errorf("failed to parse nested query: %w", err)
			}
		}
	} else {
		// Simple case - just a metric with tags
		innerExpr, err = parseSimpleMetric(metricQuery)
		if err != nil {
			return nil, fmt.Errorf("failed to parse metric: %w", err)
		}
	}

	// Create the function expression
	expr := &ir.Expr{
		Kind:   ir.ExprFunc,
		Name:   function,
		Value:  fmt.Sprintf("%s:%s", function, metricQuery),
		Args:   []ir.Expr{*innerExpr},
		Labels: make(map[string]string),
	}

	return expr, nil
}

// parseLastQuery handles queries like "last_1h:sum:system.cpu.user{host:host1}"
func parseLastQuery(lastFunction string, metricQuery string) (*ir.Expr, error) {
	// Extract the time window from the function name
	timeWindow := extractTimeWindow(lastFunction)
	
	// Parse the inner metric query
	innerExpr, err := parseSimpleMetric(metricQuery)
	if err != nil {
		return nil, fmt.Errorf("failed to parse last query metric: %w", err)
	}

	// Create function expression with time window
	expr := &ir.Expr{
		Kind:   ir.ExprFunc,
		Name:   lastFunction,
		Value:  fmt.Sprintf("%s:%s", lastFunction, metricQuery),
		Args:   []ir.Expr{*innerExpr},
		Labels: make(map[string]string),
	}
	
	// Add time window as a label
	expr.Labels["time_window"] = timeWindow

	return expr, nil
}

// extractMetricAndTags extracts the metric name and tags from a query string
func extractMetricAndTags(query string) (string, map[string]string) {
	tags := make(map[string]string)
	
	// Find the metric part (before any { tags)
	metricEnd := strings.Index(query, "{")
	if metricEnd == -1 {
		// No tags in query
		return strings.TrimSpace(query), tags
	}
	
	metricName := strings.TrimSpace(query[:metricEnd])
	
	// Extract tags if they exist
	tagString := strings.TrimSuffix(strings.TrimPrefix(query[metricEnd:], "{"), "}")
	
	if tagString != "" {
		// Parse tags (key:value pairs)
		tagParts := strings.Split(tagString, ",")
		for _, part := range tagParts {
			part = strings.TrimSpace(part)
			if strings.Contains(part, ":") {
				parts := strings.SplitN(part, ":", 2)
				if len(parts) == 2 {
					tags[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
				}
			} else if part != "" {
				// Handle tag without value (like "host")
				tags[part] = ""
			}
		}
	}
	
	return metricName, tags
}

// extractTimeWindow extracts the time window from a last function name
func extractTimeWindow(function string) string {
	// Remove 'last_' prefix to get time unit and duration
	if strings.HasPrefix(function, "last_") {
		// Pattern: last_1h, last_5m, last_1d etc.
		parts := strings.SplitN(function, "_", 2)
		if len(parts) == 2 {
			return parts[1]
		}
	}
	
	return function
}

// isTimeWindow checks if a string represents a time window specification
func isTimeWindow(s string) bool {
	timePatterns := []string{
		"last_1m", "last_5m", "last_10m", "last_1h", "last_6h", "last_12h", "last_1d",
		"1m", "5m", "10m", "1h", "6h", "12h", "1d",
	}
	
	for _, pattern := range timePatterns {
		if s == pattern {
			return true
		}
	}
	
	// Check for numeric patterns like "15m", "30s"
	re := regexp.MustCompile(`^\d+[smhd]$`)
	return re.MatchString(s)
}

// Test function to parse Datadog queries
func ParseDatadogQueryTest(query string) (*ir.Expr, error) {
	return ParseDatadogQuery(query)
}