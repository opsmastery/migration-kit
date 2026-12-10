// Package translate runs the pipeline on a snapshot: Datadog monitors and
// dashboards through the metric-name mapping packs and the PromQL writer,
// into a Prometheus rule file, Grafana and Perses dashboards, a fidelity
// report and a list of metric names that need a mapping.
//
// It does no I/O and reads no clock, so the same snapshot and options always
// give the same bytes. The CLI (opsmk translate) writes the files.
package translate

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/mapping"
	"github.com/opsmastery/migration-kit/internal/report"
	"github.com/opsmastery/migration-kit/internal/target/grafana"
	"github.com/opsmastery/migration-kit/internal/target/perses"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

// Target is the report's name for the output this package writes.
const Target = "prometheus"

// Options configures Run.
type Options struct {
	// Mappings is the set of mapping packs. Nil means no packs: every name
	// is only sanitised and listed as unmapped.
	Mappings *mapping.Set
	// Strategy is the backend's OTLP name translation strategy. Default:
	// mapping.UnderscoreEscapingWithSuffixes (the Prometheus default).
	Strategy mapping.Strategy
	// Step is the PromQL subquery step. Default: the writer's (1m).
	Step time.Duration
	// SampleInterval is how often the backend receives each series.
	// Default: the writer's (1m). See docs/design/counter-range.md.
	SampleInterval time.Duration
	// GeneratedAt and ToolVersion are written into the report.
	GeneratedAt time.Time
	ToolVersion string
	// PersesProject is the Perses project for dashboards. Default: opsmk.
	PersesProject string
	// Dashboards is the dashboard format to write: DashboardsPerses (the
	// default, ADR 0008), DashboardsGrafana or DashboardsBoth.
	Dashboards string
}

// Dashboard formats for Options.Dashboards.
const (
	DashboardsPerses  = "perses"
	DashboardsGrafana = "grafana"
	DashboardsBoth    = "both"
)

// Dashboard is one translated dashboard, in the formats Options.Dashboards
// asks for; a format not written has an empty file name and no data.
type Dashboard struct {
	Asset ir.Asset
	// GrafanaFile and PersesFile are paths relative to the output folder.
	GrafanaFile string
	Grafana     []byte
	PersesFile  string
	Perses      []byte
}

// Output is the result of Run.
type Output struct {
	// RuleFile is the Prometheus rule file, validated by the writer.
	RuleFile []byte
	// Report is the fidelity report for the monitors and dashboards.
	Report report.Fidelity
	// Dashboards are the translated dashboards, in snapshot order.
	Dashboards []Dashboard
	// Unmapped lists metric names with no simple mapping.
	Unmapped []UnmappedMetric
	// Assets are the graded monitors, then the graded dashboards.
	Assets []ir.Asset
	// Skipped counts assets of kinds this milestone does not translate.
	Skipped []Skipped
}

// UnmappedMetric is a metric name a reviewer needs to map, in JSON form.
type UnmappedMetric struct {
	Name       string   `json:"name"`
	Kind       string   `json:"kind"` // unmapped or needs_transform
	Transforms []string `json:"transforms,omitempty"`
	Assets     int      `json:"assets"`
	AssetIDs   []string `json:"assetIds"`
}

// Skipped counts assets that were not translated, with the reason.
type Skipped struct {
	Kind   ir.AssetKind `json:"kind"`
	Count  int          `json:"count"`
	Reason string       `json:"reason"`
}

var skipReasons = map[ir.AssetKind]string{
	ir.KindSLO:   "SLO translation (OpenSLO) is not built yet",
	ir.KindRoute: "notification routes (Alertmanager) are not built yet",
}

// Run translates the snapshot's monitors and dashboards.
func Run(snap ir.Snapshot, opts Options) (Output, error) {
	if err := snap.Validate(); err != nil {
		return Output{}, fmt.Errorf("translate: %w", err)
	}
	if snap.Vendor != "datadog" {
		return Output{}, fmt.Errorf("translate: vendor %q is not supported yet (supported: datadog)", snap.Vendor)
	}
	if opts.Strategy == "" {
		opts.Strategy = mapping.UnderscoreEscapingWithSuffixes
	}
	set := opts.Mappings
	if set == nil {
		var err error
		if set, err = mapping.NewSet(); err != nil {
			return Output{}, fmt.Errorf("translate: %w", err)
		}
	}
	namer, err := set.Namer(snap.Vendor, opts.Strategy, prometheus.SanitisingMapper{})
	if err != nil {
		return Output{}, fmt.Errorf("translate: %w", err)
	}

	var monitors, dashboards, retired []ir.Asset
	skipped := map[ir.AssetKind]int{}
	for _, a := range snap.Assets {
		if a.Grade == ir.GradeRetire {
			retired = append(retired, a) // marked by opsmk prune: reported, not translated
			continue
		}
		switch a.Kind {
		case ir.KindMonitor:
			monitors = append(monitors, a)
		case ir.KindDashboard:
			dashboards = append(dashboards, a)
		default:
			skipped[a.Kind]++
		}
	}
	if len(monitors) == 0 && len(dashboards) == 0 && len(retired) == 0 {
		return Output{}, errors.New("translate: the snapshot has no monitors or dashboards")
	}
	popts := prometheus.Options{Names: namer, Step: opts.Step, SampleInterval: opts.SampleInterval}

	var res prometheus.Result
	if len(monitors) > 0 {
		if res, err = prometheus.WriteRules(monitors, popts); err != nil {
			return Output{}, fmt.Errorf("translate: %w", err)
		}
	} else {
		res.Exprs = map[string]string{}
	}
	assets := append([]ir.Asset(nil), res.Assets...)
	translations := res.Exprs

	writePerses, writeGrafana := true, false
	switch opts.Dashboards {
	case "", DashboardsPerses:
	case DashboardsGrafana:
		writePerses, writeGrafana = false, true
	case DashboardsBoth:
		writeGrafana = true
	default:
		return Output{}, fmt.Errorf("translate: dashboard format %q is not perses, grafana or both", opts.Dashboards)
	}
	var dashOut []Dashboard
	files := map[string]string{}
	for _, a := range dashboards {
		tr, err := prometheus.TranslateDashboard(a, popts)
		if err != nil {
			return Output{}, fmt.Errorf("translate: %w", err)
		}
		// Both formats use the Perses resource name for their file, so a
		// dashboard's files match, and only the formats asked for render.
		name := perses.Name(tr.Asset)
		if prev, dup := files[name]; dup {
			return Output{}, fmt.Errorf("translate: dashboards %s and %s map to the same file name %s", prev, a.ID, name)
		}
		files[name] = a.ID
		d := Dashboard{Asset: tr.Asset}
		var written []string
		if writePerses {
			p, err := perses.Render(tr, perses.Options{Project: opts.PersesProject})
			if err != nil {
				return Output{}, fmt.Errorf("translate: %w", err)
			}
			d.Perses, d.PersesFile = p.JSON, "perses/"+name+".json"
			written = append(written, d.PersesFile)
		}
		if writeGrafana {
			g, err := grafana.Render(tr)
			if err != nil {
				return Output{}, fmt.Errorf("translate: %w", err)
			}
			d.Grafana, d.GrafanaFile = g.JSON, "grafana/"+name+".json"
			written = append(written, d.GrafanaFile)
		}
		dashOut = append(dashOut, d)
		assets = append(assets, tr.Asset)
		translations[a.ID] = strings.Join(written, ", ")
	}

	assets = append(assets, retired...)

	rep, err := report.Build(report.Input{
		Vendor:       snap.Vendor,
		Target:       Target,
		GeneratedAt:  opts.GeneratedAt,
		ToolVersion:  opts.ToolVersion,
		Assets:       assets,
		Translations: translations,
	})
	if err != nil {
		return Output{}, fmt.Errorf("translate: %w", err)
	}

	usedSnap := snap
	usedSnap.Assets = append(append([]ir.Asset(nil), monitors...), dashboards...)
	unmapped := []UnmappedMetric{}
	for _, u := range set.Unmapped(usedSnap) {
		unmapped = append(unmapped, UnmappedMetric{
			Name: u.Name, Kind: string(u.Kind), Transforms: u.Transforms,
			Assets: u.Assets, AssetIDs: u.AssetIDs,
		})
	}

	out := Output{RuleFile: res.RuleFile, Report: rep, Dashboards: dashOut, Unmapped: unmapped, Assets: assets, Skipped: []Skipped{}}
	for kind, n := range skipped {
		out.Skipped = append(out.Skipped, Skipped{Kind: kind, Count: n, Reason: skipReasons[kind]})
	}
	sort.Slice(out.Skipped, func(i, j int) bool { return out.Skipped[i].Kind < out.Skipped[j].Kind })
	return out, nil
}
