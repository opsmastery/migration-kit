package mapping

// Simple returns true if the entry is simple (can be mapped by the promql writer).
func (e Entry) Simple() bool {
	// Simple when scale == 1
	if e.Scale != 1 {
		return false
	}
	
	// Simple when no where clause
	if e.Where != nil && len(e.Where) > 0 {
		return false
	}
	
	// Simple when no per-metric attribute renames
	if e.Attributes != nil && len(e.Attributes) > 0 {
		return false
	}
	
	// Simple when types are compatible:
	// - vendor gauge with OTel gauge
	// - vendor count/rate with OTel sum and monotonic: true
	if e.FromType == "gauge" && e.ToType == "gauge" {
		return true
	}
	
	if (e.FromType == "count" || e.FromType == "rate") && e.ToType == "sum" && e.Monotonic {
		return true
	}
	
	return false
}