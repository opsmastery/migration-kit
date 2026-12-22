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
// ("<vendor>-<kind>-<id>"). A source that names its vendor ("datadog:...",
// "dynatrace:...", as "tvt usage" writes it) must name the snapshot's:
// a row from another vendor is an error, never a silent miss. Other
// columns are ignored. An empty last_used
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
			if v, _, ok := strings.Cut(get("source"), ":"); ok && usageVendors[v] && v != vendor {
				return nil, fmt.Errorf("prune: line %d is a %s usage row, but the snapshot is from %s: use the usage export of the same vendor", line, v, vendor)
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

// usageVendors are the vendors "tvt usage" writes rows for, as the prefix
// of the source column.
var usageVendors = map[string]bool{"datadog": true, "dynatrace": true}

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

// Kept is a retirement candidate that stays because an asset that is not
// retired uses it, directly or through other assets.
type Kept struct {
	AssetID string
	By      string // the asset that uses it
	Reason  string // why it was a candidate
}

// KeepDependencies removes from cands every asset that an asset staying
// in the estate depends on (ir.Asset.DependsOn), following chains: a used
// dashboard keeps its SLO widget's SLO, and that SLO keeps its monitors.
// Retiring a monitor that a kept SLO is computed from would break the SLO.
// Assets are walked in snapshot order, so the result is deterministic.
func KeepDependencies(assets []ir.Asset, cands []Candidate) ([]Candidate, []Kept) {
	retire := map[string]Candidate{}
	for _, c := range cands {
		retire[c.AssetID] = c
	}
	byID := make(map[string]ir.Asset, len(assets))
	var queue []string
	for _, a := range assets {
		byID[a.ID] = a
		if _, ok := retire[a.ID]; !ok {
			queue = append(queue, a.ID)
		}
	}
	var kept []Kept
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, dep := range byID[id].DependsOn {
			c, ok := retire[dep]
			if !ok {
				continue
			}
			delete(retire, dep)
			kept = append(kept, Kept{AssetID: dep, By: id, Reason: c.Reason})
			queue = append(queue, dep)
		}
	}
	var out []Candidate
	for _, c := range cands {
		if _, ok := retire[c.AssetID]; ok {
			out = append(out, c)
		}
	}
	return out, kept
}

// Note codes written by Mark.
const (
	NoteRetire        = "RETIRE_UNUSED"
	NoteKeptDependent = "KEPT_FOR_DEPENDENT"
)

// Mark returns a copy of the snapshot's assets with each candidate graded
// retire and noted with its reason, and each kept dependency noted with
// the asset that keeps it. Other assets are unchanged.
func Mark(assets []ir.Asset, cands []Candidate, kept []Kept) []ir.Asset {
	notes := map[string]ir.Note{}
	for _, c := range cands {
		notes[c.AssetID] = ir.Note{Code: NoteRetire, Message: "Proposed for retirement instead of migration: " + c.Reason + "."}
	}
	for _, k := range kept {
		notes[k.AssetID] = ir.Note{Code: NoteKeptDependent, Message: "Kept, not retired: " + k.By + " uses it, though it was " + k.Reason + "."}
	}
	out := make([]ir.Asset, len(assets))
	for i, a := range assets {
		out[i] = a
		n, ok := notes[a.ID]
		if !ok {
			continue
		}
		if n.Code == NoteRetire {
			out[i].Grade = ir.GradeRetire
		}
		out[i].Notes = append(append([]ir.Note(nil), a.Notes...), n)
	}
	return out
}
