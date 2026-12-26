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

// Fidelity grades. See docs/commands/translate.md and docs/limitations.md.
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
	// ExprKeyword is a named function argument (interval='60m'): Name is
	// the keyword, Args[0] its value.
	ExprKeyword ExprKind = "keyword"
)

// Expr is a node of a parsed query. Parsers build it; writers print it.
type Expr struct {
	Kind   ExprKind          `json:"kind"`
	Name   string            `json:"name,omitempty"`
	Value  string            `json:"value,omitempty"`
	Args   []Expr            `json:"args,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`
	// Exclude holds a metric's negated tag filters (!env:dev): tag → the
	// values a series must not have.
	Exclude map[string][]string `json:"exclude,omitempty"`
}

// Query is one query inside an asset, in the source language.
type Query struct {
	Language string `json:"language"`
	Text     string `json:"text"`
	Signal   Signal `json:"signal,omitempty"`
	Expr     *Expr  `json:"expr,omitempty"`
	// Reads is what the query reads, when a reference extractor found it
	// without building a syntax tree (Dynatrace DQL and metric selectors).
	Reads *Reads `json:"reads,omitempty"`
}

// Reads lists what a query reads: metric keys with the dimensions it
// depends on, and tables. It is a list of names, not the query's meaning.
type Reads struct {
	Metrics []MetricRead `json:"metrics,omitempty"`
	// Tables are the data objects read other than metric keys: "logs",
	// "spans", "events" and so on, sorted, no repeats.
	Tables []string `json:"tables,omitempty"`
	// Assumed is true when part of the query was not understood. The
	// lists are then a lower bound: every name in them is read in full,
	// and a name missing from them is not proof the query does not read
	// it.
	Assumed bool `json:"assumed,omitempty"`
}

// MetricRead is one metric key a query reads.
type MetricRead struct {
	Key string `json:"key"`
	// By are the dimensions the result is split by, and Filtered those
	// it filters on. Sorted, no repeats.
	By       []string `json:"by,omitempty"`
	Filtered []string `json:"filtered,omitempty"`
	// AllDimensions is true when the result may depend on every
	// dimension of the metric.
	AllDimensions bool `json:"allDimensions,omitempty"`
}

// PanelType is the kind of a dashboard panel, independent of any vendor.
type PanelType string

// Panel types. See docs/design/dashboards.md.
const (
	PanelTimeseries   PanelType = "timeseries"
	PanelStat         PanelType = "stat"
	PanelTable        PanelType = "table"
	PanelToplist      PanelType = "toplist"
	PanelHeatmap      PanelType = "heatmap"
	PanelDistribution PanelType = "distribution"
	PanelText         PanelType = "text"
	// PanelLogs lists log lines (Datadog log_stream). Its one query reads
	// logs and has no aggregate.
	PanelLogs        PanelType = "logs"
	PanelGroup       PanelType = "group"
	PanelUnsupported PanelType = "unsupported"
)

// PanelQuery is one named query of a panel. Formulas refer to it by Name.
type PanelQuery struct {
	Name  string `json:"name"`
	Query Query  `json:"query"`
}

// Layout is a panel's position in the vendor's grid. GridWidth is the
// number of columns of that grid, so writers can rescale.
type Layout struct {
	X         int `json:"x"`
	Y         int `json:"y"`
	Width     int `json:"width"`
	Height    int `json:"height"`
	GridWidth int `json:"gridWidth"`
}

// Panel is one visual element of a dashboard.
type Panel struct {
	Title    string       `json:"title,omitempty"`
	Type     PanelType    `json:"type"`
	Source   string       `json:"source,omitempty"` // the vendor's widget type
	Queries  []PanelQuery `json:"queries,omitempty"`
	Formulas []string     `json:"formulas,omitempty"` // empty: show every query
	Unit     string       `json:"unit,omitempty"`
	Text     string       `json:"text,omitempty"`
	Layout   *Layout      `json:"layout,omitempty"`
	Panels   []Panel      `json:"panels,omitempty"` // children of a group
	Grade    Grade        `json:"grade,omitempty"`
	Notes    []Note       `json:"notes,omitempty"`
}

// Variable is a dashboard template variable. Label is the label (tag) it
// filters on.
type Variable struct {
	Name    string   `json:"name"`
	Label   string   `json:"label,omitempty"`
	Default string   `json:"default,omitempty"`
	Values  []string `json:"values,omitempty"`
}

// Asset is one dashboard, monitor, SLO or notification route.
type Asset struct {
	ID        string     `json:"id"`
	Kind      AssetKind  `json:"kind"`
	Title     string     `json:"title,omitempty"`
	Origin    Origin     `json:"origin"`
	Queries   []Query    `json:"queries,omitempty"`
	Panels    []Panel    `json:"panels,omitempty"`
	Variables []Variable `json:"variables,omitempty"`
	// DependsOn lists the ids of other assets this asset uses: an SLO's
	// monitors, a composite monitor's members, a dashboard's alert and
	// SLO widgets. Sorted, no repeats. Prune keeps every asset that a
	// kept asset depends on. An id may name an asset the snapshot lacks.
	DependsOn []string        `json:"dependsOn,omitempty"`
	Grade     Grade           `json:"grade,omitempty"`
	Notes     []Note          `json:"notes,omitempty"`
	Raw       json.RawMessage `json:"raw,omitempty"`
}

// validatePanels checks panel types, grades and formula references.
func validatePanels(assetID string, panels []Panel, path string) error {
	for i, p := range panels {
		where := fmt.Sprintf("%s%d", path, i+1)
		switch p.Type {
		case PanelTimeseries, PanelStat, PanelTable, PanelToplist, PanelHeatmap, PanelDistribution, PanelText, PanelLogs, PanelGroup, PanelUnsupported:
		default:
			return fmt.Errorf("ir: asset %s: panel %s: unknown type %q", assetID, where, p.Type)
		}
		if p.Grade != "" && !p.Grade.Valid() {
			return fmt.Errorf("ir: asset %s: panel %s: unknown grade %q", assetID, where, p.Grade)
		}
		names := map[string]bool{}
		for _, q := range p.Queries {
			if q.Name == "" || names[q.Name] {
				return fmt.Errorf("ir: asset %s: panel %s: query names must be set and unique", assetID, where)
			}
			names[q.Name] = true
		}
		if err := validatePanels(assetID, p.Panels, where+"."); err != nil {
			return err
		}
	}
	return nil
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
	if len(a.Panels) > 0 && a.Kind != KindDashboard {
		return fmt.Errorf("ir: asset %s: only dashboards have panels", a.ID)
	}
	return validatePanels(a.ID, a.Panels, "")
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
	// DependenciesRecorded is true when the reader filled in each asset's
	// DependsOn. Snapshots from before it was added lack it, and prune
	// warns that it cannot follow dependencies for them.
	DependenciesRecorded bool    `json:"dependenciesRecorded,omitempty"`
	Assets               []Asset `json:"assets"`
	// LeftOut counts what the reader saw on the source and did not
	// extract, with the reason, so a later command can report it without
	// reading the source again. Sorted by What.
	LeftOut []LeftOut `json:"leftOut,omitempty"`
}

// LeftOut is a group of source objects a reader counted and did not
// extract.
type LeftOut struct {
	What   string `json:"what"`
	Count  int    `json:"count"`
	Reason string `json:"reason"`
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

// MetricMapping is how a vendor metric reads on the target, as a mapping
// pack entry gives it, already in the target's names. Readers of mapping
// packs produce it and query writers consume it, so neither depends on the
// other. See docs/design/mapping-transforms.md.
type MetricMapping struct {
	// Name is the target metric name.
	Name string
	// Pack is the mapping pack the entry came from, for notes.
	Pack string
	// Scale converts units: target value = vendor value × Scale (> 0).
	Scale float64
	// Where holds label matchers that pick the vendor metric out of the
	// target metric (label → value).
	Where map[string]string
	// Labels renames vendor tags to target labels (tag → label).
	Labels map[string]string
	// ResourceLabels are the target labels that come from resource
	// attributes (label → attribute), which a backend may not store as
	// labels.
	ResourceLabels map[string]string
	// Read is how to read the target metric to get the vendor value:
	// "" (as is), "rate" or "increase" (a cumulative counter).
	Read string
	// Fold collapses target labels the vendor metric does not have
	// (label → sum, avg, min or max; one operation per mapping).
	Fold map[string]string
	// Gauge is true when the target metric is known to be a gauge or a
	// non-monotonic sum.
	Gauge bool
	// Histogram is true when the target metric is an explicit-bucket
	// histogram, stored as Name_bucket, Name_sum and Name_count, and the
	// vendor metric is a distribution.
	Histogram bool
}
