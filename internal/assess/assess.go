// Package assess sizes a migration before any work starts: how many assets
// of each kind, how many translate automatically, which can be retired
// instead of migrated, and an effort estimate from an explicit model.
//
// It runs the real translation in memory, so its grades are the same ones
// opsmk translate would write. It does no I/O and reads no clock.
package assess

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/prune"
	"github.com/opsmastery/migration-kit/internal/translate"
)

// SchemaVersion identifies the JSON layout of an Assessment.
const SchemaVersion = "opsmk.dev/assess/v1alpha1"

// EffortModel is hours of human work per item. The estimate is only as good
// as these numbers; they are printed with every estimate so a reader can
// check them, and can be changed with flags.
type EffortModel struct {
	ReviewApproximateMonitor float64 `json:"reviewApproximateMonitor"`
	ReviewApproximatePanel   float64 `json:"reviewApproximatePanel"`
	RebuildManualMonitor     float64 `json:"rebuildManualMonitor"`
	RebuildManualPanel       float64 `json:"rebuildManualPanel"`
	ReviewApproximateSLO     float64 `json:"reviewApproximateSLO"`
	RebuildSLO               float64 `json:"rebuildSLO"`
	SignOffRetire            float64 `json:"signOffRetire"`
}

// DefaultEffort is a starting model, not a measurement: a quarter hour to
// review an approximate monitor or SLO, six minutes per approximate panel,
// an hour to rebuild a manual monitor or SLO, half an hour per manual panel,
// and three minutes to sign off a retirement.
var DefaultEffort = EffortModel{
	ReviewApproximateMonitor: 0.25,
	ReviewApproximatePanel:   0.1,
	RebuildManualMonitor:     1,
	RebuildManualPanel:       0.5,
	ReviewApproximateSLO:     0.25,
	RebuildSLO:               1,
	SignOffRetire:            0.05,
}

// Options configures Run.
type Options struct {
	Translate translate.Options
	// Usage is optional usage evidence. Without it nothing is retired.
	Usage prune.Usage
	// Now is the reference time for idleness. Required with Usage.
	Now time.Time
	// Idle is the retirement threshold. Default: prune.DefaultIdle.
	Idle time.Duration
	// Effort is the effort model. Zero value: DefaultEffort.
	Effort *EffortModel
}

// Grades counts assets or panels by grade.
type Grades struct {
	Total       int `json:"total"`
	Exact       int `json:"exact"`
	Approximate int `json:"approximate"`
	Manual      int `json:"manual"`
	Retire      int `json:"retire"`
}

func (g *Grades) add(gr ir.Grade) {
	g.Total++
	switch gr {
	case ir.GradeExact:
		g.Exact++
	case ir.GradeApproximate:
		g.Approximate++
	case ir.GradeManual:
		g.Manual++
	case ir.GradeRetire:
		g.Retire++
	}
}

// KindSummary is one asset kind's counts.
type KindSummary struct {
	Kind ir.AssetKind `json:"kind"`
	Grades
	// NotTranslated counts assets of a kind opsmk does not translate yet.
	NotTranslated int    `json:"notTranslated,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

// EffortLine is one row of the estimate.
type EffortLine struct {
	What      string  `json:"what"`
	Count     int     `json:"count"`
	HoursEach float64 `json:"hoursEach"`
	Hours     float64 `json:"hours"`
}

// NoteCount is how many assets carry a note code.
type NoteCount struct {
	Code   string `json:"code"`
	Assets int    `json:"assets"`
}

// Retirement is an asset proposed for retirement.
type Retirement struct {
	AssetID string       `json:"assetId"`
	Kind    ir.AssetKind `json:"kind"`
	Title   string       `json:"title"`
	Reason  string       `json:"reason"`
}

// Assessment is the result of Run.
type Assessment struct {
	SchemaVersion string        `json:"schemaVersion"`
	Vendor        string        `json:"vendor"`
	Assets        int           `json:"assets"`
	Kinds         []KindSummary `json:"kinds"`
	Panels        Grades        `json:"panels"`
	// AutoShare is the share of migrated (not retired, translatable) assets
	// graded exact or approximate.
	AutoShare      float64      `json:"autoShare"`
	Retire         []Retirement `json:"retire"`
	UsageEvidence  bool         `json:"usageEvidence"`
	UnmappedNames  int          `json:"unmappedMetricNames"`
	TransformNames int          `json:"transformMetricNames"`
	TopNotes       []NoteCount  `json:"topNotes"`
	Effort         []EffortLine `json:"effort"`
	EffortHours    float64      `json:"effortHours"`
	EffortModel    EffortModel  `json:"effortModel"`
}

// Run assesses a snapshot.
func Run(snap ir.Snapshot, opts Options) (Assessment, error) {
	if err := snap.Validate(); err != nil {
		return Assessment{}, fmt.Errorf("assess: %w", err)
	}
	model := DefaultEffort
	if opts.Effort != nil {
		model = *opts.Effort
	}
	if opts.Idle <= 0 {
		opts.Idle = prune.DefaultIdle
	}
	if opts.Usage != nil && opts.Now.IsZero() {
		return Assessment{}, fmt.Errorf("assess: usage evidence needs a reference time")
	}

	res := Assessment{SchemaVersion: SchemaVersion, Vendor: snap.Vendor, Assets: len(snap.Assets),
		Retire: []Retirement{}, TopNotes: []NoteCount{}, EffortModel: model, UsageEvidence: opts.Usage != nil}

	// Retire first: retired assets are not translated or estimated.
	retired := map[string]bool{}
	byID := map[string]ir.Asset{}
	for _, a := range snap.Assets {
		byID[a.ID] = a
	}
	if opts.Usage != nil {
		cands, _ := prune.KeepDependencies(snap.Assets, prune.Candidates(snap.Assets, opts.Usage, opts.Now, opts.Idle))
		for _, c := range cands {
			a := byID[c.AssetID]
			retired[c.AssetID] = true
			res.Retire = append(res.Retire, Retirement{AssetID: a.ID, Kind: a.Kind, Title: a.Title, Reason: c.Reason})
		}
	}
	keep := snap
	keep.Assets = nil
	for _, a := range snap.Assets {
		if !retired[a.ID] {
			keep.Assets = append(keep.Assets, a)
		}
	}

	kinds := map[ir.AssetKind]*KindSummary{}
	kind := func(k ir.AssetKind) *KindSummary {
		if kinds[k] == nil {
			kinds[k] = &KindSummary{Kind: k}
		}
		return kinds[k]
	}
	for _, r := range res.Retire {
		kind(r.Kind).add(ir.GradeRetire)
	}

	notes := map[string]int{}
	var translated []ir.Asset
	if hasTranslatable(keep) {
		out, err := translate.Run(keep, opts.Translate)
		if err != nil {
			return Assessment{}, fmt.Errorf("assess: %w", err)
		}
		translated = out.Assets
		for _, u := range out.Unmapped {
			if u.Kind == "needs_transform" {
				res.TransformNames++
			} else {
				res.UnmappedNames++
			}
		}
		for _, s := range out.Skipped {
			ks := kind(s.Kind)
			ks.NotTranslated += s.Count
			ks.Total += s.Count
			ks.Reason = s.Reason
		}
	} else {
		for _, a := range keep.Assets {
			ks := kind(a.Kind)
			ks.NotTranslated++
			ks.Total++
			ks.Reason = "not translated yet"
		}
	}

	var auto, migrated int
	for _, a := range translated {
		kind(a.Kind).add(a.Grade)
		migrated++
		if a.Grade == ir.GradeExact || a.Grade == ir.GradeApproximate {
			auto++
		}
		seen := map[string]bool{}
		for _, n := range a.Notes {
			if n.Code == "PANEL_GRADES" {
				continue // a summary, not a finding
			}
			if !seen[n.Code] {
				seen[n.Code] = true
				notes[n.Code]++
			}
		}
		if a.Kind == ir.KindDashboard {
			countPanels(a.Panels, &res.Panels)
		}
	}
	if migrated > 0 {
		res.AutoShare = float64(auto) / float64(migrated)
	}

	for _, k := range []ir.AssetKind{ir.KindMonitor, ir.KindDashboard, ir.KindSLO, ir.KindRoute} {
		if ks := kinds[k]; ks != nil {
			res.Kinds = append(res.Kinds, *ks)
		}
	}
	for code, n := range notes {
		res.TopNotes = append(res.TopNotes, NoteCount{Code: code, Assets: n})
	}
	sort.Slice(res.TopNotes, func(i, j int) bool {
		if res.TopNotes[i].Assets != res.TopNotes[j].Assets {
			return res.TopNotes[i].Assets > res.TopNotes[j].Assets
		}
		return res.TopNotes[i].Code < res.TopNotes[j].Code
	})
	if len(res.TopNotes) > 10 {
		res.TopNotes = res.TopNotes[:10]
	}

	mon := kinds[ir.KindMonitor]
	if mon == nil {
		mon = &KindSummary{}
	}
	slo := kinds[ir.KindSLO]
	if slo == nil {
		slo = &KindSummary{}
	}
	lines := []EffortLine{
		{What: "Review approximate monitors", Count: mon.Approximate, HoursEach: model.ReviewApproximateMonitor},
		{What: "Rebuild manual monitors", Count: mon.Manual, HoursEach: model.RebuildManualMonitor},
		{What: "Review approximate panels", Count: res.Panels.Approximate, HoursEach: model.ReviewApproximatePanel},
		{What: "Rebuild manual panels", Count: res.Panels.Manual, HoursEach: model.RebuildManualPanel},
		{What: "Review approximate SLOs", Count: slo.Approximate, HoursEach: model.ReviewApproximateSLO},
		{What: "Rebuild manual SLOs", Count: slo.Manual, HoursEach: model.RebuildSLO},
		{What: "Sign off retirements", Count: len(res.Retire), HoursEach: model.SignOffRetire},
	}
	for _, l := range lines {
		if l.Count == 0 {
			continue
		}
		l.Hours = float64(l.Count) * l.HoursEach
		res.Effort = append(res.Effort, l)
		res.EffortHours += l.Hours
	}
	if res.Effort == nil {
		res.Effort = []EffortLine{}
	}
	return res, nil
}

func hasTranslatable(s ir.Snapshot) bool {
	for _, a := range s.Assets {
		if a.Kind == ir.KindMonitor || a.Kind == ir.KindDashboard || a.Kind == ir.KindSLO {
			return true
		}
	}
	return false
}

func countPanels(ps []ir.Panel, g *Grades) {
	for _, p := range ps {
		if p.Type == ir.PanelGroup {
			countPanels(p.Panels, g)
			continue
		}
		g.add(p.Grade)
	}
}

// WriteJSON writes the assessment as indented JSON.
func (a Assessment) WriteJSON(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(a)
}

// WriteText writes a plain-text summary for a terminal.
func (a Assessment) WriteText(w io.Writer) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Estate: %d %s assets\n\n", a.Assets, a.Vendor)
	fmt.Fprintf(&b, "  %-10s %6s %6s %7s %7s %7s %10s\n", "kind", "total", "exact", "approx", "manual", "retire", "not built")
	for _, k := range a.Kinds {
		fmt.Fprintf(&b, "  %-10s %6d %6d %7d %7d %7d %10d\n", k.Kind, k.Total, k.Exact, k.Approximate, k.Manual, k.Retire, k.NotTranslated)
	}
	if a.Panels.Total > 0 {
		fmt.Fprintf(&b, "  %-10s %6d %6d %7d %7d %7s %10s\n", "(panels)", a.Panels.Total, a.Panels.Exact, a.Panels.Approximate, a.Panels.Manual, "-", "-")
	}
	fmt.Fprintf(&b, "\nTranslated automatically: %.0f%% of migrated monitors and dashboards (exact or approximate).\n", a.AutoShare*100)
	fmt.Fprintf(&b, "Metric names: %d with no mapping, %d needing a query transform.\n", a.UnmappedNames, a.TransformNames)
	switch {
	case !a.UsageEvidence:
		b.WriteString("Retire: no usage evidence given (--usage), so nothing is proposed for retirement.\n")
	case len(a.Retire) == 0:
		b.WriteString("Retire: no asset is idle past the threshold.\n")
	default:
		fmt.Fprintf(&b, "Retire: %d asset(s) proposed, not migrated:\n", len(a.Retire))
		for _, r := range a.Retire {
			fmt.Fprintf(&b, "  - %s %q: %s\n", r.Kind, r.Title, r.Reason)
		}
	}
	if len(a.TopNotes) > 0 {
		b.WriteString("\nMost common notes:\n")
		for _, n := range a.TopNotes {
			fmt.Fprintf(&b, "  %-32s %d assets\n", n.Code, n.Assets)
		}
	}
	fmt.Fprintf(&b, "\nEffort estimate: %.1f hours\n", a.EffortHours)
	for _, l := range a.Effort {
		fmt.Fprintf(&b, "  %-36s %5d x %.2f h = %6.1f h\n", l.What, l.Count, l.HoursEach, l.Hours)
	}
	b.WriteString("The estimate uses the hours per item shown; change them with the --effort-* flags.\n")
	_, err := io.WriteString(w, b.String())
	return err
}
