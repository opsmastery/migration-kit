package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"time"

	"github.com/opsmastery/migration-kit/internal/grade"
	"github.com/opsmastery/migration-kit/internal/ir"
)

// SchemaVersion identifies the JSON fidelity report format.
const SchemaVersion = "opsmk.dev/report/fidelity/v1alpha1"

// Input is what a fidelity report is built from.
type Input struct {
	// Vendor is the source vendor of the estate, for example "datadog".
	Vendor string
	// Target names the output format, for example "prometheus-rules".
	Target string
	// GeneratedAt is written into the report. Pass a fixed time in tests.
	GeneratedAt time.Time
	// ToolVersion is the opsmk version that produced the report.
	ToolVersion string
	// Assets are translated assets. Every one must pass ir.ValidateGraded.
	Assets []ir.Asset
	// Translations optionally maps an asset ID to its translated query, for
	// example the PromQL expression. Assets without an entry show none.
	Translations map[string]string
}

// Fidelity is the fidelity report. Its JSON form is the stable contract.
type Fidelity struct {
	SchemaVersion string     `json:"schemaVersion"`
	Vendor        string     `json:"vendor"`
	Target        string     `json:"target,omitempty"`
	GeneratedAt   time.Time  `json:"generatedAt"`
	ToolVersion   string     `json:"toolVersion,omitempty"`
	Coverage      Coverage   `json:"coverage"`
	NoteCodes     []CodeStat `json:"noteCodes"`
	Rows          []Row      `json:"rows"`
}

// Coverage counts grades. AutoShare is (exact + approximate) over the assets
// that are not retired, as in grade.Summarize.
type Coverage struct {
	Total       int     `json:"total"`
	Exact       int     `json:"exact"`
	Approximate int     `json:"approximate"`
	Manual      int     `json:"manual"`
	Retire      int     `json:"retire"`
	AutoShare   float64 `json:"autoShare"`
}

// CodeStat counts how many assets carry a note code, so a reviewer sees the
// most common reasons for a non-exact grade first.
type CodeStat struct {
	Code   string `json:"code"`
	Assets int    `json:"assets"`
}

// Row is one asset in the fidelity table.
type Row struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind"`
	Title       string    `json:"title,omitempty"`
	OriginID    string    `json:"originId,omitempty"`
	OriginURL   string    `json:"originUrl,omitempty"`
	Owner       string    `json:"owner,omitempty"`
	Grade       ir.Grade  `json:"grade"`
	Source      []string  `json:"source,omitempty"`
	Translation string    `json:"translation,omitempty"`
	Notes       []ir.Note `json:"notes,omitempty"`
}

// rowOrder puts the assets that need attention first.
var rowOrder = map[ir.Grade]int{
	ir.GradeManual:      0,
	ir.GradeApproximate: 1,
	ir.GradeExact:       2,
	ir.GradeRetire:      3,
}

// Build validates the assets and assembles the report. It returns every
// invalid asset in one error rather than stopping at the first.
func Build(in Input) (Fidelity, error) {
	if in.Vendor == "" {
		return Fidelity{}, fmt.Errorf("report: vendor is required")
	}
	var bad []error
	seen := make(map[string]struct{}, len(in.Assets))
	for _, a := range in.Assets {
		if err := a.ValidateGraded(); err != nil {
			bad = append(bad, err)
			continue
		}
		if _, dup := seen[a.ID]; dup {
			bad = append(bad, fmt.Errorf("report: duplicate asset id %s", a.ID))
		}
		seen[a.ID] = struct{}{}
	}
	for id := range in.Translations {
		if _, ok := seen[id]; !ok {
			bad = append(bad, fmt.Errorf("report: translation for unknown asset %s", id))
		}
	}
	if len(bad) > 0 {
		sort.Slice(bad, func(i, j int) bool { return bad[i].Error() < bad[j].Error() })
		return Fidelity{}, fmt.Errorf("report: %d problem(s): %w", len(bad), errors.Join(bad...))
	}

	cov, err := grade.Summarize(in.Assets)
	if err != nil {
		return Fidelity{}, fmt.Errorf("report: %w", err)
	}

	codes := map[string]int{}
	rows := make([]Row, 0, len(in.Assets))
	for _, a := range in.Assets {
		perAsset := map[string]struct{}{}
		for _, n := range a.Notes {
			perAsset[n.Code] = struct{}{}
		}
		for c := range perAsset {
			codes[c]++
		}
		r := Row{
			ID:          a.ID,
			Kind:        string(a.Kind),
			Title:       a.Title,
			OriginID:    a.Origin.ID,
			OriginURL:   a.Origin.URL,
			Owner:       a.Origin.Owner,
			Grade:       a.Grade,
			Translation: in.Translations[a.ID],
			Notes:       append([]ir.Note(nil), a.Notes...),
		}
		for _, q := range a.Queries {
			r.Source = append(r.Source, q.Text)
		}
		rows = append(rows, r)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if oi, oj := rowOrder[rows[i].Grade], rowOrder[rows[j].Grade]; oi != oj {
			return oi < oj
		}
		return rows[i].ID < rows[j].ID
	})

	stats := make([]CodeStat, 0, len(codes))
	for c, n := range codes {
		stats = append(stats, CodeStat{Code: c, Assets: n})
	}
	sort.Slice(stats, func(i, j int) bool {
		if stats[i].Assets != stats[j].Assets {
			return stats[i].Assets > stats[j].Assets
		}
		return stats[i].Code < stats[j].Code
	})

	return Fidelity{
		SchemaVersion: SchemaVersion,
		Vendor:        in.Vendor,
		Target:        in.Target,
		GeneratedAt:   in.GeneratedAt.UTC(),
		ToolVersion:   in.ToolVersion,
		Coverage: Coverage{
			Total:       cov.Total,
			Exact:       cov.Exact,
			Approximate: cov.Approximate,
			Manual:      cov.Manual,
			Retire:      cov.Retire,
			AutoShare:   cov.AutoShare,
		},
		NoteCodes: stats,
		Rows:      rows,
	}, nil
}

// WriteJSON writes the report as indented JSON with a trailing newline.
func (f Fidelity) WriteJSON(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(f); err != nil {
		return fmt.Errorf("report: json: %w", err)
	}
	return nil
}

// ReadJSON decodes a report written by WriteJSON, rejecting unknown fields
// and other schema versions.
func ReadJSON(r io.Reader) (Fidelity, error) {
	var f Fidelity
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return Fidelity{}, fmt.Errorf("report: json: %w", err)
	}
	if f.SchemaVersion != SchemaVersion {
		return Fidelity{}, fmt.Errorf("report: unsupported schema version %q (want %q)", f.SchemaVersion, SchemaVersion)
	}
	return f, nil
}

// percent formats a 0–1 share as a whole-number percentage.
func percent(share float64) string {
	return fmt.Sprintf("%.0f%%", share*100)
}
