// Package ir defines the vendor-neutral model of observability assets.
//
// Every source reader emits IR and every target writer consumes it, so adding
// a vendor costs one reader plus one writer, not one converter per pair
// (see docs/adr/0001-canonical-ir.md).
package ir

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// SchemaVersion identifies the IR format written into snapshots.
const SchemaVersion = "opsmk.dev/ir/v1alpha1"

// AssetKind is the type of an observability asset.
type AssetKind string

// Asset kinds.
const (
	KindDashboard AssetKind = "dashboard"
	KindMonitor   AssetKind = "monitor"
	KindSLO       AssetKind = "slo"
	KindRoute     AssetKind = "route"
)

// Valid reports whether k is a known kind.
func (k AssetKind) Valid() bool {
	switch k {
	case KindDashboard, KindMonitor, KindSLO, KindRoute:
		return true
	}
	return false
}

// Grade is the fidelity grade of a translated asset.
type Grade string

// Fidelity grades. See docs/SPEC.md, "Fidelity grade for every asset".
const (
	GradeExact       Grade = "exact"
	GradeApproximate Grade = "approximate"
	GradeManual      Grade = "manual"
	GradeRetire      Grade = "retire"
)

// Valid reports whether g is a known grade.
func (g Grade) Valid() bool {
	switch g {
	case GradeExact, GradeApproximate, GradeManual, GradeRetire:
		return true
	}
	return false
}

// ParseGrade converts a string to a Grade.
func ParseGrade(s string) (Grade, error) {
	g := Grade(s)
	if !g.Valid() {
		return "", fmt.Errorf("ir: unknown grade %q", s)
	}
	return g, nil
}

// Signal is the telemetry signal a query reads.
type Signal string

// Signals.
const (
	SignalMetrics Signal = "metrics"
	SignalLogs    Signal = "logs"
	SignalTraces  Signal = "traces"
)

// Origin records where an asset came from.
type Origin struct {
	Vendor string   `json:"vendor"`
	ID     string   `json:"id"`
	Name   string   `json:"name,omitempty"`
	Owner  string   `json:"owner,omitempty"`
	Tags   []string `json:"tags,omitempty"`
	URL    string   `json:"url,omitempty"`
}

// Note explains anything that changed meaning or could not be translated.
type Note struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ExprKind is the kind of a query syntax-tree node.
type ExprKind string

// Expression kinds.
const (
	ExprMetric    ExprKind = "metric"
	ExprFunc      ExprKind = "func"
	ExprAggregate ExprKind = "aggregate"
	ExprBinary    ExprKind = "binary"
	ExprNumber    ExprKind = "number"
	ExprString    ExprKind = "string"
)

// Expr is a node of a parsed query. Parsers build it; writers print it.
type Expr struct {
	Kind   ExprKind          `json:"kind"`
	Name   string            `json:"name,omitempty"`
	Value  string            `json:"value,omitempty"`
	Args   []Expr            `json:"args,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`
}

// Query is one query inside an asset, in the source language.
type Query struct {
	Language string `json:"language"`
	Text     string `json:"text"`
	Signal   Signal `json:"signal,omitempty"`
	Expr     *Expr  `json:"expr,omitempty"`
}

// Asset is one dashboard, monitor, SLO or notification route.
type Asset struct {
	ID      string          `json:"id"`
	Kind    AssetKind       `json:"kind"`
	Title   string          `json:"title,omitempty"`
	Origin  Origin          `json:"origin"`
	Queries []Query         `json:"queries,omitempty"`
	Grade   Grade           `json:"grade,omitempty"`
	Notes   []Note          `json:"notes,omitempty"`
	Raw     json.RawMessage `json:"raw,omitempty"`
}

// Validate checks structure only, so it also accepts freshly extracted,
// not yet graded assets.
func (a Asset) Validate() error {
	if a.ID == "" {
		return errors.New("ir: asset has no id")
	}
	if !a.Kind.Valid() {
		return fmt.Errorf("ir: asset %s: unknown kind %q", a.ID, a.Kind)
	}
	if a.Origin.Vendor == "" {
		return fmt.Errorf("ir: asset %s: origin has no vendor", a.ID)
	}
	if a.Grade != "" && !a.Grade.Valid() {
		return fmt.Errorf("ir: asset %s: unknown grade %q", a.ID, a.Grade)
	}
	return nil
}

// ValidateGraded checks a translated asset. It enforces "never translate
// silently": any grade other than exact needs at least one note.
func (a Asset) ValidateGraded() error {
	if err := a.Validate(); err != nil {
		return err
	}
	if a.Grade == "" {
		return fmt.Errorf("ir: asset %s: not graded", a.ID)
	}
	if a.Grade != GradeExact && len(a.Notes) == 0 {
		return fmt.Errorf("ir: asset %s: grade %q needs a note explaining why", a.ID, a.Grade)
	}
	return nil
}

// Snapshot is the read-only extraction of one vendor estate.
type Snapshot struct {
	SchemaVersion string    `json:"schemaVersion"`
	Vendor        string    `json:"vendor"`
	ExtractedAt   time.Time `json:"extractedAt"`
	Assets        []Asset   `json:"assets"`
}

// Validate checks the version, vendor and that asset ids are unique.
func (s Snapshot) Validate() error {
	if s.SchemaVersion != SchemaVersion {
		return fmt.Errorf("ir: unsupported schema version %q (want %q)", s.SchemaVersion, SchemaVersion)
	}
	if s.Vendor == "" {
		return errors.New("ir: snapshot has no vendor")
	}
	seen := make(map[string]struct{}, len(s.Assets))
	for _, a := range s.Assets {
		if err := a.Validate(); err != nil {
			return err
		}
		if _, dup := seen[a.ID]; dup {
			return fmt.Errorf("ir: duplicate asset id %s", a.ID)
		}
		seen[a.ID] = struct{}{}
	}
	return nil
}
