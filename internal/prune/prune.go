// Package prune finds assets nobody uses, so they are retired instead of
// migrated. Usage evidence comes from a plain CSV (or, later, TVT's usage
// graph); an asset with no evidence is never proposed for retirement.
package prune

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
)

// DefaultIdle is the spec's retirement threshold: unused for 90 days.
const DefaultIdle = 90 * 24 * time.Hour

// Usage maps an asset id to the last time it was used. A zero time means the
// evidence window showed no use at all.
type Usage map[string]time.Time

var layouts = []string{time.RFC3339, "2006-01-02"}

func parseTime(s string) (time.Time, error) {
	for _, l := range layouts {
		if t, err := time.Parse(l, s); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("prune: cannot parse time %q (use RFC 3339 or YYYY-MM-DD)", s)
}

// ReadUsageCSV reads rows of "asset_id,last_used" with a header line. An empty
// last_used means no use was observed. When an id repeats, the latest time wins.
func ReadUsageCSV(r io.Reader) (Usage, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = 2
	head, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("prune: reading header: %w", err)
	}
	if strings.TrimSpace(head[0]) != "asset_id" || strings.TrimSpace(head[1]) != "last_used" {
		return nil, errors.New(`prune: header must be "asset_id,last_used"`)
	}
	u := Usage{}
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			return u, nil
		}
		if err != nil {
			return nil, fmt.Errorf("prune: %w", err)
		}
		id := strings.TrimSpace(rec[0])
		if id == "" {
			return nil, errors.New("prune: row with empty asset_id")
		}
		var t time.Time
		if s := strings.TrimSpace(rec[1]); s != "" {
			if t, err = parseTime(s); err != nil {
				return nil, err
			}
		}
		if prev, ok := u[id]; !ok || t.After(prev) {
			u[id] = t
		}
	}
}

// Candidate is an asset proposed for retirement, with the reason.
type Candidate struct {
	AssetID  string
	LastUsed time.Time // zero when no use was observed
	Reason   string
}

// Candidates returns assets whose last use is older than idle at now. Assets
// without a usage row are skipped: no evidence, no retirement.
func Candidates(assets []ir.Asset, u Usage, now time.Time, idle time.Duration) []Candidate {
	var out []Candidate
	for _, a := range assets {
		last, ok := u[a.ID]
		if !ok {
			continue
		}
		switch {
		case last.IsZero():
			out = append(out, Candidate{AssetID: a.ID, Reason: "no use observed in the evidence window"})
		case now.Sub(last) > idle:
			days := int(now.Sub(last).Hours() / 24)
			out = append(out, Candidate{
				AssetID: a.ID, LastUsed: last,
				Reason: fmt.Sprintf("last used %d days ago (threshold %d days)", days, int(idle.Hours()/24)),
			})
		}
	}
	return out
}
