// Package translate runs the pipeline on a snapshot: Datadog monitors,
// dashboards and SLOs through the metric-name mapping packs and the PromQL
// writer, into a Prometheus rule file, Grafana and Perses dashboards,
// OpenSLO files, a fidelity report and a list of metric names that need a
// mapping. Log monitors go to a Loki rule file through the LogQL writer;
// trace-analytics monitors are graded with their TraceQL, and get no rule.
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
	"github.com/opsmastery/migration-kit/internal/target/loki"
	"github.com/opsmastery/migration-kit/internal/target/openslo"
	"github.com/opsmastery/migration-kit/internal/target/perses"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
	"github.com/opsmastery/migration-kit/internal/target/tempo"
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
	// LokiRuleFile is the Loki ruler file for log monitors; empty when the
	// snapshot has none.
	LokiRuleFile []byte
	// Report is the fidelity report for the monitors and dashboards.
	Report report.Fidelity
	// Dashboards are the translated dashboards, in snapshot order.
	Dashboards []Dashboard
	// SLOs are the OpenSLO files of the translated SLOs, in snapshot
	// order; a manual SLO has none.
	SLOs []SLOFile
	// Unmapped lists metric names with no simple mapping.
	Unmapped []UnmappedMetric
	// Assets are the graded monitors (metric, then log, then
	// trace-analytics), then the dashboards, SLOs and retired assets.
	Assets []ir.Asset
	// Skipped counts assets of kinds this milestone does not translate.
	Skipped []Skipped
}

// SLOFile is one OpenSLO document.
type SLOFile struct {
	AssetID string
	// File is the path relative to the output folder.
	File string
	YAML []byte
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

	var monitors, logMonitors, traceMonitors, dashboards, slos, retired []ir.Asset
	skipped := map[ir.AssetKind]int{}
	for _, a := range snap.Assets {
		if a.Grade == ir.GradeRetire {
			retired = append(retired, a) // marked by opsmk prune: reported, not translated
			continue
		}
		switch a.Kind {
		case ir.KindMonitor:
			switch {
			case loki.IsLogMonitor(a):
				logMonitors = append(logMonitors, a)
			case tempo.IsTraceMonitor(a):
				traceMonitors = append(traceMonitors, a)
			default:
				monitors = append(monitors, a)
			}
		case ir.KindDashboard:
			dashboards = append(dashboards, a)
		case ir.KindSLO:
			slos = append(slos, a)
		default:
			skipped[a.Kind]++
		}
	}
	if len(monitors)+len(logMonitors)+len(traceMonitors) == 0 && len(dashboards) == 0 && len(slos) == 0 && len(retired) == 0 {
		return Output{}, errors.New("translate: the snapshot has no monitors, dashboards or SLOs")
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

	var lokiFile []byte
	if len(logMonitors) > 0 {
		lr, err := loki.WriteRules(logMonitors)
		if err != nil {
			return Output{}, fmt.Errorf("translate: %w", err)
		}
		lokiFile = lr.RuleFile
		assets = append(assets, lr.Assets...)
		for id, expr := range lr.Exprs {
			translations[id] = expr
		}
	}
	for _, a := range traceMonitors {
		tr, err := tempo.TranslateMonitor(a)
		if err != nil {
			return Output{}, fmt.Errorf("translate: %w", err)
		}
		// Manual: no rule and no translation in the report; the
		// TRACE_MONITOR_NO_RULER note carries the TraceQL.
		assets = append(assets, tr.Asset)
	}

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
		// Perses queries log panels in Loki; span panels stay text.
		ppopts := popts
		ppopts.Events = perses.TranslateEvents
		tr, err := prometheus.TranslateDashboard(a, ppopts)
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
		// Grafana queries log and span panels in Loki and Tempo; Perses
		// queries log panels and keeps span panels as text. The report's
		// asset is the Perses one when Perses is written (its grade is the
		// lower), else Grafana's.
		gtr := tr
		if writeGrafana {
			gopts := popts
			gopts.Events = grafana.TranslateEvents
			if gtr, err = prometheus.TranslateDashboard(a, gopts); err != nil {
				return Output{}, fmt.Errorf("translate: %w", err)
			}
			if !writePerses {
				d.Asset = gtr.Asset
			}
		}
		if writePerses {
			p, err := perses.Render(tr, perses.Options{Project: opts.PersesProject})
			if err != nil {
				return Output{}, fmt.Errorf("translate: %w", err)
			}
			d.Perses, d.PersesFile = p.JSON, "perses/"+name+".json"
			written = append(written, d.PersesFile)
		}
		if writeGrafana {
			g, err := grafana.Render(gtr)
			if err != nil {
				return Output{}, fmt.Errorf("translate: %w", err)
			}
			d.Grafana, d.GrafanaFile = g.JSON, "grafana/"+name+".json"
			written = append(written, d.GrafanaFile)
		}
		dashOut = append(dashOut, d)
		assets = append(assets, d.Asset)
		translations[a.ID] = strings.Join(written, ", ")
	}

	var sloOut []SLOFile
	sloFiles := map[string]string{}
	// In id order, so which of two SLOs on one file name is written does
	// not depend on the snapshot's order.
	sort.SliceStable(slos, func(i, j int) bool { return slos[i].ID < slos[j].ID })
	for _, a := range slos {
		tr, err := openslo.Translate(a, popts)
		if err != nil {
			return Output{}, fmt.Errorf("translate: %w", err)
		}
		// Two SLOs on one file name (not expected: names carry a hash when
		// an id has to be changed): the later one is manual, so nothing is
		// overwritten.
		for _, f := range tr.Files {
			p := "openslo/" + f.Name + ".yaml"
			if prev, dup := sloFiles[p]; dup {
				tr.Asset.Grade = ir.GradeManual
				tr.Asset.Notes = append(tr.Asset.Notes, ir.Note{Code: openslo.NoteFileCollision,
					Message: fmt.Sprintf("Its file name %s is already used by SLO %s; rebuild this SLO by hand.", p, prev)})
				tr.Files = nil
				break
			}
		}
		var written []string
		for _, f := range tr.Files {
			p := "openslo/" + f.Name + ".yaml"
			sloFiles[p] = a.ID
			sloOut = append(sloOut, SLOFile{AssetID: a.ID, File: p, YAML: f.YAML})
			written = append(written, p)
		}
		assets = append(assets, tr.Asset)
		if len(written) > 0 {
			translations[a.ID] = strings.Join(written, ", ")
		}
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
	usedSnap.Assets = append(append(append([]ir.Asset(nil), monitors...), dashboards...), slos...)
	unmapped := []UnmappedMetric{}
	for _, u := range set.Unmapped(usedSnap) {
		unmapped = append(unmapped, UnmappedMetric{
			Name: u.Name, Kind: string(u.Kind), Transforms: u.Transforms,
			Assets: u.Assets, AssetIDs: u.AssetIDs,
		})
	}

	out := Output{RuleFile: res.RuleFile, LokiRuleFile: lokiFile, Report: rep, Dashboards: dashOut, SLOs: sloOut, Unmapped: unmapped, Assets: assets, Skipped: []Skipped{}}
	for kind, n := range skipped {
		out.Skipped = append(out.Skipped, Skipped{Kind: kind, Count: n, Reason: skipReasons[kind]})
	}
	sort.Slice(out.Skipped, func(i, j int) bool { return out.Skipped[i].Kind < out.Skipped[j].Kind })
	return out, nil
}
