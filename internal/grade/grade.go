// Package grade rolls fidelity grades up from queries and panels to assets
// and reports coverage across an estate.
package grade

import (
	"fmt"

	"github.com/opsmastery/migration-kit/internal/ir"
)

func severity(g ir.Grade) (int, error) {
	switch g {
	case ir.GradeExact:
		return 0, nil
	case ir.GradeApproximate:
		return 1, nil
	case ir.GradeManual:
		return 2, nil
	}
	return 0, fmt.Errorf("grade: %q cannot be rolled up (only exact, approximate, manual)", g)
}

// Worst returns the least faithful of the given grades. An asset is only as
// faithful as its worst part. Retire is an asset-level decision and is
// rejected here, as is an empty input.
func Worst(gs ...ir.Grade) (ir.Grade, error) {
	if len(gs) == 0 {
		return "", fmt.Errorf("grade: nothing to roll up")
	}
	worst := gs[0]
	ws, err := severity(worst)
	if err != nil {
		return "", err
	}
	for _, g := range gs[1:] {
		s, err := severity(g)
		if err != nil {
			return "", err
		}
		if s > ws {
			worst, ws = g, s
		}
	}
	return worst, nil
}

// Coverage summarises the grades of an estate.
type Coverage struct {
	Total       int
	Exact       int
	Approximate int
	Manual      int
	Retire      int
	// AutoShare is (exact + approximate) divided by the assets that are not
	// retired. Retired assets are excluded because they are not migrated.
	AutoShare float64
}

// Summarize counts grades and computes AutoShare. Ungraded assets are an
// error: a coverage report must not hide them.
func Summarize(assets []ir.Asset) (Coverage, error) {
	var c Coverage
	for _, a := range assets {
		switch a.Grade {
		case ir.GradeExact:
			c.Exact++
		case ir.GradeApproximate:
			c.Approximate++
		case ir.GradeManual:
			c.Manual++
		case ir.GradeRetire:
			c.Retire++
		default:
			return Coverage{}, fmt.Errorf("grade: asset %s has no valid grade (%q)", a.ID, a.Grade)
		}
		c.Total++
	}
	if migrated := c.Total - c.Retire; migrated > 0 {
		c.AutoShare = float64(c.Exact+c.Approximate) / float64(migrated)
	}
	return c, nil
}
