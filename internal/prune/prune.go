// Package prune finds assets nobody uses, so they are retired instead of
// migrated. Usage evidence comes from a plain CSV, such as the one
// "tvt usage" writes; an asset with no evidence is never proposed for
// retirement.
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
func ReadUsageCSV(r io.Reader) (Usage, error) { return ReadUsage(r, "") }

// ReadUsage reads a usage export in either layout:
//
//	asset_id,last_used               ids as opsmk writes them (datadog-dashboard-abc)
//	kind,id,last_used[,source]       vendor ids, as audit-trail exports list them
//
// The second layout needs vendor to build opsmk asset ids
// ("<vendor>-<kind>-<id>"). Extra columns are ignored. An empty last_used
// means no use was observed; when an id repeats, the latest time wins.
func ReadUsage(r io.Reader, vendor string) (Usage, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	head, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("prune: reading header: %w", err)
	}
	col := map[string]int{}
	for i, h := range head {
		col[strings.ToLower(strings.TrimSpace(h))] = i
	}
	_, hasAsset := col["asset_id"]
	_, hasKind := col["kind"]
	_, hasID := col["id"]
	_, hasLast := col["last_used"]
	switch {
	case !hasLast:
		return nil, errors.New(`prune: header needs a "last_used" column`)
	case hasAsset:
	case hasKind && hasID:
		if vendor == "" {
			return nil, errors.New("prune: a kind,id usage file needs the snapshot's vendor")
		}
	default:
		return nil, errors.New(`prune: header must be "asset_id,last_used" or "kind,id,last_used"`)
	}
	need := col["last_used"]
	for _, c := range []string{"asset_id", "kind", "id"} {
		if i, ok := col[c]; ok && i > need {
			need = i
		}
	}
	u := Usage{}
	for line := 2; ; line++ {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			return u, nil
		}
		if err != nil {
			return nil, fmt.Errorf("prune: %w", err)
		}
		if len(rec) <= need {
			return nil, fmt.Errorf("prune: line %d has %d fields, want at least %d", line, len(rec), need+1)
		}
		get := func(name string) string {
			i := col[name]
			if i >= len(rec) {
				return ""
			}
			return strings.TrimSpace(rec[i])
		}
		id := get("asset_id")
		if !hasAsset {
			kind, vid := get("kind"), get("id")
			if kind == "" || vid == "" {
				return nil, fmt.Errorf("prune: line %d: empty kind or id", line)
			}
			id = vendor + "-" + kind + "-" + vid
		}
		if id == "" {
			return nil, errors.New("prune: row with empty asset_id")
		}
		var t time.Time
		if s := get("last_used"); s != "" {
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

// NoteRetire is the note on an asset marked for retirement.
const NoteRetire = "RETIRE_UNUSED"

// Mark returns a copy of the snapshot's assets with each candidate graded
// retire and noted with its reason. Other assets are unchanged.
func Mark(assets []ir.Asset, cands []Candidate) []ir.Asset {
	why := map[string]string{}
	for _, c := range cands {
		why[c.AssetID] = c.Reason
	}
	out := make([]ir.Asset, len(assets))
	for i, a := range assets {
		out[i] = a
		if r, ok := why[a.ID]; ok {
			out[i].Grade = ir.GradeRetire
			out[i].Notes = append(append([]ir.Note(nil), a.Notes...), ir.Note{Code: NoteRetire, Message: "Proposed for retirement instead of migration: " + r + "."})
		}
	}
	return out
}
