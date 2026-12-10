package mapping

import (
	"cmp"
	"slices"

	"github.com/opsmastery/migration-kit/internal/ir"
)

// UnmappedKind says why a metric name is listed by Unmapped.
type UnmappedKind string

// Kinds of Unmapped items.
const (
	// KindUnmapped: no pack has an entry for the name.
	KindUnmapped UnmappedKind = "unmapped"
	// KindNeedsTransform: an entry exists but is not Simple, so the writer
	// can't use it yet.
	KindNeedsTransform UnmappedKind = "needs_transform"
)

// maxAssetIDs is how many example asset IDs an Unmapped item carries.
const maxAssetIDs = 5

// Unmapped is a vendor metric name that a migration can't map by name alone.
type Unmapped struct {
	Name       string
	Kind       UnmappedKind
	Transforms []string // for needs_transform: what the query needs
	Assets     int      // number of assets whose queries use the name
	AssetIDs   []string // up to five, sorted
}

// Unmapped lists the metric names used by the snapshot's parsed queries
// that have no entry, or whose entry is not Simple. Queries without a
// parsed tree are skipped: their metric names are unknown, and the reader
// has already graded them manual. Items are sorted by asset count, highest
// first, then by name.
func (s *Set) Unmapped(snap ir.Snapshot) []Unmapped {
	assetsByName := map[string][]string{}
	for _, a := range snap.Assets {
		names := map[string]bool{}
		for _, q := range a.Queries {
			if q.Expr != nil {
				collectMetrics(*q.Expr, names)
			}
		}
		for n := range names {
			assetsByName[n] = append(assetsByName[n], a.ID)
		}
	}

	var out []Unmapped
	for name, ids := range assetsByName {
		item := Unmapped{Name: name, Kind: KindUnmapped, Assets: len(ids)}
		if e, ok := s.Lookup(snap.Vendor, name); ok {
			if len(e.Blockers()) == 0 {
				continue // the writer applies this entry
			}
			item.Kind = KindNeedsTransform
			item.Transforms = e.Transforms()
		}
		slices.Sort(ids)
		item.AssetIDs = ids[:min(len(ids), maxAssetIDs)]
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b Unmapped) int {
		return cmp.Or(cmp.Compare(b.Assets, a.Assets), cmp.Compare(a.Name, b.Name))
	})
	return out
}

func collectMetrics(e ir.Expr, into map[string]bool) {
	if e.Kind == ir.ExprMetric && e.Name != "" {
		into[e.Name] = true
	}
	for _, a := range e.Args {
		collectMetrics(a, into)
	}
}
