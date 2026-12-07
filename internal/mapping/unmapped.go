package mapping

import (
	"sort"
	
	"github.com/opsmastery/migration-kit/internal/ir"
)

// Unmapped represents an unmapped metric name.
type Unmapped struct {
	Name       string
	Count      int
	AssetIDs   []string
	Type       UnmappedType // "unmapped" or "needs_transform"
}

// UnmappedType represents the type of unmapped entry.
type UnmappedType string

const (
	UnmappedTypeUnmapped     UnmappedType = "unmapped"
	UnmappedTypeNeedsTransform UnmappedType = "needs_transform"
)

// Unmapped returns a list of all unmapped metric names in the snapshot.
func (s *Set) Unmapped(snapshot ir.Snapshot) []Unmapped {
	// Track all seen metrics
	metricCounts := make(map[string]*Unmapped)
	
	// Walk through all queries in all assets
	for _, asset := range snapshot.Assets {
		for _, query := range asset.Queries {
			if query.Expr != nil {
				s.walkExpr(query.Expr, metricCounts, asset.ID)
			}
		}
	}
	
	// Convert to slice and sort
	var result []Unmapped
	for _, unmapped := range metricCounts {
		result = append(result, *unmapped)
	}
	
	// Sort by count (descending), then by name (ascending)
	sort.Slice(result, func(i, j int) bool {
		if result[i].Count != result[j].Count {
			return result[i].Count > result[j].Count
		}
		return result[i].Name < result[j].Name
	})
	
	return result
}

// walkExpr recursively walks the expression tree to find metric names.
func (s *Set) walkExpr(expr *ir.Expr, metricCounts map[string]*Unmapped, assetID string) {
	if expr == nil {
		return
	}
	
	// If this is a metric node, check if it's mapped
	if expr.Kind == ir.ExprMetric {
		entry, found := s.Lookup("datadog", expr.Name)
		
		// Check if we already have an entry for this name
		unmapped, exists := metricCounts[expr.Name]
		if !exists {
			unmapped = &Unmapped{
				Name:     expr.Name,
				Count:    0,
				AssetIDs: make([]string, 0),
				Type:     UnmappedTypeUnmapped,
			}
			metricCounts[expr.Name] = unmapped
		}
		
		// Increment count and add asset ID
		unmapped.Count++
		unmapped.AssetIDs = append(unmapped.AssetIDs, assetID)
		
		// If the entry exists but is not simple, mark as needs_transform
		if found && !entry.Simple() {
			unmapped.Type = UnmappedTypeNeedsTransform
		}
	}
	
	// Recursively walk arguments
	for _, arg := range expr.Args {
		s.walkExpr(&arg, metricCounts, assetID)
	}
}