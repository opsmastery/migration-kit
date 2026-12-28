// Package perses writes translated dashboards as Perses Dashboard resources
// (Perses v1 API) using the core plugins: TimeSeriesChart, StatChart,
// Table, BarChart, HeatMapChart, HistogramChart, LogsTable, Markdown,
// PrometheusTimeSeriesQuery, LokiTimeSeriesQuery, LokiLogQuery and
// PrometheusLabelValuesVariable. It reads only
// the IR and the PromQL writer's output (ADR 0001).
//
// Output is checked with percli lint from Perses v0.55.1 and the plugin
// schemas that release pins. See docs/design/dashboards.md.
package perses

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

// DefaultProject is the Perses project dashboards are written into.
const DefaultProject = "opsmk"

const gridWidth = 24

// Options configures the writer.
type Options struct {
	// Project is the Perses project. Default: DefaultProject.
	Project string
}

// Result is one written dashboard.
type Result struct {
	// JSON is the Dashboard resource, ready for percli apply.
	JSON []byte
	// Name is the resource's metadata.name.
	Name string
	// Asset is the dashboard regraded by its translated panels.
	Asset ir.Asset
}

// WriteDashboard translates and renders one dashboard asset.
func WriteDashboard(a ir.Asset, prom prometheus.Options, opts Options) (Result, error) {
	tr, err := prometheus.TranslateDashboard(a, prom)
	if err != nil {
		return Result{}, err
	}
	return Render(tr, opts)
}

// Render renders an already translated dashboard.
func Render(tr prometheus.DashboardResult, opts Options) (Result, error) {
	if opts.Project == "" {
		opts.Project = DefaultProject
	}
	a := tr.Asset
	w := &writer{panels: map[string]panel{}}
	top := grid{Kind: "Grid"}
	var groups []grid
	for _, tp := range tr.Panels {
		if tp.Panel.Type == ir.PanelGroup {
			g := grid{Kind: "Grid"}
			g.Spec.Display = &gridDisplay{Title: tp.Panel.Title, Collapse: &collapse{Open: true}}
			g.Spec.Items = []gridItem{}
			for _, c := range tp.Children {
				if c.Panel.Type == ir.PanelGroup {
					// Perses grids do not nest: flatten deeper groups.
					for _, cc := range c.Children {
						g.Spec.Items = append(g.Spec.Items, w.item(cc, &g))
					}
					continue
				}
				g.Spec.Items = append(g.Spec.Items, w.item(c, &g))
			}
			groups = append(groups, g)
			continue
		}
		top.Spec.Items = append(top.Spec.Items, w.item(tp, &top))
	}
	var layouts []grid
	if len(top.Spec.Items) > 0 {
		layouts = append(layouts, top)
	}
	layouts = append(layouts, groups...)

	title := a.Title
	if title == "" {
		title = a.ID
	}
	d := dashboard{Kind: "Dashboard"}
	d.Metadata.Name = Name(a)
	d.Metadata.Project = opts.Project
	d.Spec.Display = display{Name: title, Description: fmt.Sprintf("Migrated by opsmk from %s %s (%s). Fidelity: %s.", a.Origin.Vendor, a.Kind, a.Origin.ID, a.Grade)}
	d.Spec.Duration = "6h"
	d.Spec.Variables = variables(a.Variables)
	d.Spec.Panels = w.panels
	d.Spec.Layouts = layouts
	if d.Spec.Layouts == nil {
		d.Spec.Layouts = []grid{}
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(d); err != nil {
		return Result{}, fmt.Errorf("perses: %w", err)
	}
	return Result{JSON: buf.Bytes(), Name: d.Metadata.Name, Asset: a}, nil
}

// Name is the dashboard's Perses resource name: letters, digits, '_', '-'
// and '.', at most 75 characters.
func Name(a ir.Asset) string {
	s := "opsmk-" + a.Origin.Vendor + "-" + a.Origin.ID
	var b strings.Builder
	for _, r := range s {
		if r == '-' || r == '_' || r == '.' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteRune('-')
		}
	}
	out := b.String()
	if len(out) > 75 {
		out = out[:75]
	}
	return out
}

type dashboard struct {
	Kind     string `json:"kind"`
	Metadata struct {
		Name    string `json:"name"`
		Project string `json:"project"`
	} `json:"metadata"`
	Spec struct {
		Display   display          `json:"display"`
		Duration  string           `json:"duration"`
		Variables []variable       `json:"variables"`
		Panels    map[string]panel `json:"panels"`
		Layouts   []grid           `json:"layouts"`
	} `json:"spec"`
}

type display struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type plugin struct {
	Kind string `json:"kind"`
	Spec any    `json:"spec"`
}

type variable struct {
	Kind string `json:"kind"`
	Spec struct {
		Name           string   `json:"name"`
		Display        display  `json:"display"`
		AllowAllValue  bool     `json:"allowAllValue"`
		AllowMultiple  bool     `json:"allowMultiple"`
		CustomAllValue string   `json:"customAllValue,omitempty"`
		DefaultValue   []string `json:"defaultValue,omitempty"`
		Plugin         plugin   `json:"plugin"`
	} `json:"spec"`
}

func variables(vs []ir.Variable) []variable {
	out := []variable{}
	for _, v := range vs {
		label := v.Label
		if label == "" {
			label = v.Name
		}
		pv := variable{Kind: "ListVariable"}
		pv.Spec.Name = v.Name
		pv.Spec.Display = display{Name: v.Name}
		pv.Spec.AllowAllValue, pv.Spec.AllowMultiple, pv.Spec.CustomAllValue = true, true, ".*"
		if v.Default != "" && v.Default != "*" {
			pv.Spec.DefaultValue = []string{v.Default}
		}
		pv.Spec.Plugin = plugin{Kind: "PrometheusLabelValuesVariable", Spec: map[string]any{"labelName": prometheus.LabelName(label)}}
		out = append(out, pv)
	}
	return out
}

type query struct {
	Kind string `json:"kind"`
	Spec struct {
		Plugin plugin `json:"plugin"`
	} `json:"spec"`
}

type panel struct {
	Kind string `json:"kind"`
	Spec struct {
		Display display `json:"display"`
		Plugin  plugin  `json:"plugin"`
		Queries []query `json:"queries,omitempty"`
	} `json:"spec"`
}

type grid struct {
	Kind string `json:"kind"`
	Spec struct {
		Display *gridDisplay `json:"display,omitempty"`
		Items   []gridItem   `json:"items"`
	} `json:"spec"`
}

type gridDisplay struct {
	Title    string    `json:"title"`
	Collapse *collapse `json:"collapse,omitempty"`
}

type collapse struct {
	Open bool `json:"open"`
}

type gridItem struct {
	X       int               `json:"x"`
	Y       int               `json:"y"`
	Width   int               `json:"width"`
	Height  int               `json:"height"`
	Content map[string]string `json:"content"`
}

var chartPlugins = map[ir.PanelType]string{
	ir.PanelTimeseries:   "TimeSeriesChart",
	ir.PanelStat:         "StatChart",
	ir.PanelTable:        "Table",
	ir.PanelToplist:      "BarChart",
	ir.PanelHeatmap:      "HeatMapChart",
	ir.PanelDistribution: "HistogramChart",
}

// Units maps IR units to Perses format units.
var Units = map[string]string{"%": "percent", "By": "bytes", "s": "seconds", "ms": "milliseconds", "{req}/s": "requests/sec"}

type writer struct {
	panels map[string]panel
	n      int
}

// item adds the panel and returns its grid item, placed from the vendor
// layout scaled to 24 columns, or flowed two to a row without one.
func (w *writer) item(tp prometheus.TranslatedPanel, g *grid) gridItem {
	w.n++
	key := fmt.Sprintf("panel-%d", w.n)
	w.panels[key] = render(tp)
	it := gridItem{Content: map[string]string{"$ref": "#/spec/panels/" + key}}
	l := tp.Panel.Layout
	if l == nil || l.GridWidth <= 0 {
		k := len(g.Spec.Items)
		it.X, it.Y, it.Width, it.Height = (k%2)*12, (k/2)*6, 12, 6
		return it
	}
	scale := float64(gridWidth) / float64(l.GridWidth)
	vscale := 3.0 // Perses rows are 30px; Datadog's ordered units are about 3 of them
	if l.GridWidth != 12 {
		vscale = scale * 1.5
	}
	it.X = int(float64(l.X)*scale + 0.5)
	it.Width = max(int(float64(l.Width)*scale+0.5), 1)
	it.Y = int(float64(l.Y)*vscale + 0.5)
	it.Height = max(int(float64(l.Height)*vscale+0.5), 2)
	if it.X+it.Width > gridWidth {
		it.X = max(gridWidth-it.Width, 0)
	}
	return it
}

func render(tp prometheus.TranslatedPanel) panel {
	p, r := tp.Panel, tp.Result
	var out panel
	out.Kind = "Panel"
	out.Spec.Display = display{Name: p.Title}
	if out.Spec.Display.Name == "" {
		out.Spec.Display.Name = map[bool]string{true: "Text", false: p.Source}[p.Type == ir.PanelText]
	}
	if p.Type == ir.PanelText {
		out.Spec.Plugin = plugin{Kind: "Markdown", Spec: map[string]any{"text": p.Text}}
		return out
	}
	kind, ok := chartPlugins[p.Type]
	if p.Type == ir.PanelLogs {
		kind, ok = "LogsTable", true
	}
	// Loki targets have query plugins; Tempo targets have none here.
	for _, t := range r.Targets {
		if t.Datasource != "" && t.Datasource != "loki" {
			ok = false
		}
	}
	if !ok || r.Grade == ir.GradeManual || len(r.Targets) == 0 {
		out.Spec.Display.Description = "Not migrated: rebuild by hand."
		out.Spec.Plugin = plugin{Kind: "Markdown", Spec: map[string]any{"text": manualText(p, r)}}
		return out
	}
	out.Spec.Display.Description = notesText(r.Notes)
	spec := map[string]any{}
	format := map[string]any{}
	if u, ok := Units[p.Unit]; ok {
		format["unit"] = u
	}
	loki := len(r.Targets) > 0 && r.Targets[0].Datasource == "loki"
	switch p.Type {
	case ir.PanelLogs:
		spec["showTime"] = true
		spec["enableDetails"] = true
	case ir.PanelStat:
		spec["calculation"] = "mean"
		if loki {
			// The query covers the whole range at every point: the last
			// point is the value over the dashboard's time range.
			spec["calculation"] = "last"
		}
		if len(format) > 0 {
			spec["format"] = format
		}
	case ir.PanelToplist:
		spec["calculation"] = "last"
		spec["sort"] = "desc"
		if len(format) > 0 {
			spec["format"] = format
		}
	case ir.PanelTimeseries:
		if len(format) > 0 {
			spec["yAxis"] = map[string]any{"format": format}
		}
	}
	out.Spec.Plugin = plugin{Kind: kind, Spec: spec}
	for _, t := range r.Targets {
		q := query{Kind: "TimeSeriesQuery"}
		qs := map[string]any{"query": t.Expr}
		switch {
		case p.Type == ir.PanelLogs:
			q.Kind = "LogQuery"
			q.Spec.Plugin = plugin{Kind: "LokiLogQuery", Spec: qs}
		case t.Datasource == "loki":
			q.Spec.Plugin = plugin{Kind: "LokiTimeSeriesQuery", Spec: qs}
		default:
			if len(p.Formulas) > 0 {
				qs["seriesNameFormat"] = t.Legend
			}
			q.Spec.Plugin = plugin{Kind: "PrometheusTimeSeriesQuery", Spec: qs}
		}
		out.Spec.Queries = append(out.Spec.Queries, q)
	}
	return out
}

func manualText(p ir.Panel, r prometheus.PanelResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**Not migrated** (%s widget). Rebuild this panel by hand.\n\n", p.Source)
	if len(p.Queries) > 0 {
		b.WriteString("Original queries:\n\n")
		for _, q := range p.Queries {
			fmt.Fprintf(&b, "- `%s`: `%s`\n", q.Name, strings.ReplaceAll(q.Query.Text, "`", "'"))
		}
		for _, f := range p.Formulas {
			fmt.Fprintf(&b, "- formula: `%s`\n", f)
		}
		b.WriteString("\n")
	}
	if len(r.Notes) > 0 {
		b.WriteString("Why:\n\n")
		for _, n := range r.Notes {
			fmt.Fprintf(&b, "- %s: %s\n", n.Code, n.Message)
		}
	}
	return b.String()
}

func notesText(ns []ir.Note) string {
	if len(ns) == 0 {
		return ""
	}
	seen := map[string]bool{}
	var codes []string
	for _, n := range ns {
		if !seen[n.Code] {
			seen[n.Code] = true
			codes = append(codes, n.Code)
		}
	}
	return "Migrated by opsmk (approximate). Notes: " + strings.Join(codes, ", ")
}
