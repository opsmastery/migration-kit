// Package grafana writes translated dashboards as Grafana dashboard JSON
// (schemaVersion 39) over a Prometheus data source chosen by a dashboard
// variable. It reads only the IR and the PromQL writer's output (ADR 0001).
//
// See docs/design/dashboards.md.
package grafana

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

// SchemaVersion is the Grafana dashboard schema version written.
const SchemaVersion = 39

const gridWidth = 24

// Result is one written dashboard.
type Result struct {
	// JSON is the dashboard model, ready for the Grafana import API or
	// file provisioning.
	JSON []byte
	// Asset is the dashboard regraded by its translated panels.
	Asset ir.Asset
}

// WriteDashboard translates and renders one dashboard asset.
func WriteDashboard(a ir.Asset, opts prometheus.Options) (Result, error) {
	if opts.Events == nil {
		opts.Events = TranslateEvents
	}
	tr, err := prometheus.TranslateDashboard(a, opts)
	if err != nil {
		return Result{}, err
	}
	return Render(tr)
}

// Render renders an already translated dashboard.
func Render(tr prometheus.DashboardResult) (Result, error) {
	a := tr.Asset
	w := &writer{nextID: 1}
	w.panels(tr.Panels, 0)
	d := dashboard{
		UID:           uid(a),
		Title:         a.Title,
		Tags:          []string{"opsmk", "migrated-from-" + a.Origin.Vendor},
		Timezone:      "browser",
		SchemaVersion: SchemaVersion,
		Editable:      true,
		Time:          timeRange{From: "now-6h", To: "now"},
		Templating:    templating{List: w.datasourceVariables(variables(a.Variables))},
		Panels:        w.out,
		Description:   fmt.Sprintf("Migrated by opsmk from %s %s (%s). Fidelity: %s.", a.Origin.Vendor, a.Kind, a.Origin.ID, a.Grade),
	}
	if d.Title == "" {
		d.Title = a.ID
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(d); err != nil {
		return Result{}, fmt.Errorf("grafana: %w", err)
	}
	return Result{JSON: buf.Bytes(), Asset: a}, nil
}

// uid is a stable dashboard UID of at most 40 characters.
func uid(a ir.Asset) string {
	s := "opsmk-" + a.Origin.Vendor + "-" + a.Origin.ID
	var b strings.Builder
	for _, r := range s {
		if r == '-' || r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteRune('-')
		}
	}
	out := b.String()
	if len(out) > 40 {
		out = out[:40]
	}
	return out
}

type dashboard struct {
	UID           string     `json:"uid"`
	Title         string     `json:"title"`
	Description   string     `json:"description,omitempty"`
	Tags          []string   `json:"tags"`
	Timezone      string     `json:"timezone"`
	SchemaVersion int        `json:"schemaVersion"`
	Editable      bool       `json:"editable"`
	Time          timeRange  `json:"time"`
	Templating    templating `json:"templating"`
	Panels        []panel    `json:"panels"`
}

type timeRange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type templating struct {
	List []variable `json:"list"`
}

type dsRef struct {
	Type string `json:"type"`
	UID  string `json:"uid"`
}

var (
	promDS  = &dsRef{Type: "prometheus", UID: "${datasource}"}
	lokiDS  = &dsRef{Type: "loki", UID: "${" + lokiVariable + "}"}
	tempoDS = &dsRef{Type: "tempo", UID: "${" + tempoVariable + "}"}
)

type variable struct {
	Name       string          `json:"name"`
	Label      string          `json:"label,omitempty"`
	Type       string          `json:"type"`
	Query      any             `json:"query"`
	Definition string          `json:"definition,omitempty"`
	Datasource *dsRef          `json:"datasource,omitempty"`
	Refresh    int             `json:"refresh"`
	IncludeAll bool            `json:"includeAll"`
	AllValue   string          `json:"allValue,omitempty"`
	Multi      bool            `json:"multi"`
	Current    *variableOption `json:"current,omitempty"`
	Sort       int             `json:"sort"`
}

type variableOption struct {
	Text  any `json:"text"`
	Value any `json:"value"`
}

func variables(vs []ir.Variable) []variable {
	out := []variable{{Name: "datasource", Label: "Data source", Type: "datasource", Query: "prometheus", Refresh: 1}}
	for _, v := range vs {
		label := v.Label
		if label == "" {
			label = v.Name
		}
		ln := prometheus.LabelName(label)
		def := fmt.Sprintf("label_values(%s)", ln)
		gv := variable{
			Name: v.Name, Label: v.Name, Type: "query", Definition: def, Datasource: promDS,
			Query:   map[string]any{"query": def, "refId": "PrometheusVariableQueryEditor-VariableQuery", "qryType": 1},
			Refresh: 2, IncludeAll: true, AllValue: ".*", Multi: true, Sort: 1,
		}
		cur := "$__all"
		if v.Default != "" && v.Default != "*" {
			cur = v.Default
		}
		gv.Current = &variableOption{Text: []string{cur}, Value: []string{cur}}
		out = append(out, gv)
	}
	return out
}

type gridPos struct {
	H int `json:"h"`
	W int `json:"w"`
	X int `json:"x"`
	Y int `json:"y"`
}

type target struct {
	RefID        string `json:"refId"`
	Expr         string `json:"expr,omitempty"`
	LegendFormat string `json:"legendFormat,omitempty"`
	Datasource   *dsRef `json:"datasource"`
	Instant      bool   `json:"instant,omitempty"`
	Range        bool   `json:"range"`
	Format       string `json:"format,omitempty"`
	// Loki and Tempo query fields.
	QueryType        string `json:"queryType,omitempty"`
	EditorMode       string `json:"editorMode,omitempty"`
	Query            string `json:"query,omitempty"`
	MetricsQueryType string `json:"metricsQueryType,omitempty"`
	Limit            int    `json:"limit,omitempty"`
	TableType        string `json:"tableType,omitempty"`
}

type panel struct {
	ID          int            `json:"id"`
	Type        string         `json:"type"`
	Title       string         `json:"title"`
	Description string         `json:"description,omitempty"`
	GridPos     gridPos        `json:"gridPos"`
	Datasource  *dsRef         `json:"datasource,omitempty"`
	Targets     []target       `json:"targets,omitempty"`
	Options     map[string]any `json:"options,omitempty"`
	FieldConfig *fieldConfig   `json:"fieldConfig,omitempty"`
	Collapsed   *bool          `json:"collapsed,omitempty"`
	Panels      []panel        `json:"panels,omitempty"`
}

type fieldConfig struct {
	Defaults  map[string]any `json:"defaults"`
	Overrides []any          `json:"overrides"`
}

var panelTypes = map[ir.PanelType]string{
	ir.PanelTimeseries:   "timeseries",
	ir.PanelStat:         "stat",
	ir.PanelTable:        "table",
	ir.PanelToplist:      "bargauge",
	ir.PanelHeatmap:      "heatmap",
	ir.PanelDistribution: "histogram",
}

// Units maps IR units to Grafana unit ids.
var Units = map[string]string{"%": "percent", "By": "bytes", "s": "s", "ms": "ms", "{req}/s": "reqps"}

type writer struct {
	usesLoki, usesTempo bool
	nextID              int
	out                 []panel
	flowed              int // panels placed without a layout
}

// pos converts a vendor layout to a 24-column grid. Panels without a
// layout flow two to a row.
func (w *writer) pos(l *ir.Layout, yOffset int) gridPos {
	if l == nil || l.GridWidth <= 0 {
		p := gridPos{W: 12, H: 8, X: (w.flowed % 2) * 12, Y: yOffset + (w.flowed/2)*8}
		w.flowed++
		return p
	}
	scale := float64(gridWidth) / float64(l.GridWidth)
	// Datadog's ordered grid is 12 columns with height units about a
	// quarter of a Grafana row; free layouts use small square units.
	vscale := 4.0
	if l.GridWidth != 12 {
		vscale = scale * 2
	}
	p := gridPos{
		X: int(float64(l.X)*scale + 0.5), W: int(float64(l.Width)*scale + 0.5),
		Y: int(float64(l.Y)*vscale+0.5) + yOffset, H: int(float64(l.Height)*vscale + 0.5),
	}
	if p.W < 1 {
		p.W = 1
	}
	if p.X+p.W > gridWidth {
		p.X = max(gridWidth-p.W, 0)
	}
	if p.H < 2 {
		p.H = 2
	}
	return p
}

func (w *writer) id() int { id := w.nextID; w.nextID++; return id }

func (w *writer) panels(tps []prometheus.TranslatedPanel, yOffset int) {
	for _, tp := range tps {
		if tp.Panel.Type == ir.PanelGroup {
			gp := w.pos(tp.Panel.Layout, yOffset)
			collapsed := false
			w.out = append(w.out, panel{ID: w.id(), Type: "row", Title: tp.Panel.Title, Collapsed: &collapsed,
				GridPos: gridPos{H: 1, W: gridWidth, X: 0, Y: gp.Y}})
			w.panels(tp.Children, gp.Y+1)
			continue
		}
		w.out = append(w.out, w.panel(tp, yOffset))
	}
}

func (w *writer) panel(tp prometheus.TranslatedPanel, yOffset int) panel {
	p, r := tp.Panel, tp.Result
	gp := w.pos(p.Layout, yOffset)
	out := panel{ID: w.id(), Title: p.Title, GridPos: gp}
	gtype, ok := panelTypes[p.Type]
	if p.Type == ir.PanelText {
		out.Type = "text"
		out.Options = map[string]any{"mode": "markdown", "content": p.Text}
		return out
	}
	if p.Type == ir.PanelLogs {
		gtype, ok = "logs", true
	}
	if !ok || r.Grade == ir.GradeManual || len(r.Targets) == 0 {
		out.Type = "text"
		out.Options = map[string]any{"mode": "markdown", "content": manualText(p, r)}
		out.Description = "Not migrated: rebuild by hand. See the panel text and the fidelity report."
		return out
	}
	out.Type = gtype
	out.Datasource = promDS
	out.Description = notesText(r.Notes)
	if r.Targets[0].Datasource != "" {
		return w.eventPanel(out, p, r)
	}
	for i, t := range r.Targets {
		gt := target{RefID: refID(i), Expr: t.Expr, LegendFormat: "__auto", Datasource: promDS, Range: true}
		switch p.Type {
		case ir.PanelTable, ir.PanelToplist:
			gt.Instant, gt.Range, gt.Format = true, false, "table"
		case ir.PanelHeatmap:
			gt.Format = "heatmap"
		}
		if len(p.Formulas) > 0 {
			gt.LegendFormat = t.Legend
		}
		out.Targets = append(out.Targets, gt)
	}
	defaults := map[string]any{}
	if u, ok := Units[p.Unit]; ok {
		defaults["unit"] = u
	}
	out.FieldConfig = &fieldConfig{Defaults: defaults, Overrides: []any{}}
	switch p.Type {
	case ir.PanelStat:
		out.Options = map[string]any{"reduceOptions": map[string]any{"calcs": []string{"mean"}, "fields": "", "values": false}}
	case ir.PanelToplist:
		out.Options = map[string]any{"orientation": "horizontal", "displayMode": "basic",
			"reduceOptions": map[string]any{"calcs": []string{"lastNotNull"}, "values": true, "limit": 10}}
	case ir.PanelTable:
		out.Options = map[string]any{"showHeader": true}
	}
	return out
}

func refID(i int) string {
	if i < 26 {
		return string(rune('A' + i))
	}
	return fmt.Sprintf("Q%d", i)
}

// manualText is the markdown shown in place of a panel that was not
// migrated: what it was, its original queries, and why.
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

// notesText lists a panel's note codes for its description.
func notesText(ns []ir.Note) string {
	if len(ns) == 0 {
		return ""
	}
	codes := map[string]bool{}
	for _, n := range ns {
		codes[n.Code] = true
	}
	list := make([]string, 0, len(codes))
	for c := range codes {
		list = append(list, c)
	}
	sort.Strings(list)
	return "Migrated by opsmk (approximate). Notes: " + strings.Join(list, ", ")
}

// eventPanel fills a panel whose targets are LogQL or TraceQL.
func (w *writer) eventPanel(out panel, p ir.Panel, r prometheus.PanelResult) panel {
	ds := lokiDS
	if r.Targets[0].Datasource == "tempo" {
		ds = tempoDS
		w.usesTempo = true
	} else {
		w.usesLoki = true
	}
	out.Datasource = ds
	for i, t := range r.Targets {
		gt := target{RefID: refID(i), Datasource: ds}
		switch t.Datasource {
		case "tempo":
			gt.QueryType, gt.Query, gt.Limit, gt.TableType = "traceql", t.Expr, 20, "traces"
			gt.MetricsQueryType = "range"
			if t.Instant {
				gt.MetricsQueryType = "instant"
			}
		default:
			gt.Expr, gt.EditorMode, gt.QueryType = t.Expr, "code", "range"
			gt.Range = true
			if t.Instant {
				gt.QueryType, gt.Instant, gt.Range = "instant", true, false
			}
			if p.Type != ir.PanelLogs {
				gt.LegendFormat = "__auto"
			}
		}
		out.Targets = append(out.Targets, gt)
	}
	if p.Type == ir.PanelLogs {
		out.Options = map[string]any{"showTime": true, "wrapLogMessage": true, "sortOrder": "Descending", "enableLogDetails": true}
		return out
	}
	defaults := map[string]any{}
	if u, ok := Units[eventUnit(p, r)]; ok {
		defaults["unit"] = u
	}
	out.FieldConfig = &fieldConfig{Defaults: defaults, Overrides: []any{}}
	switch p.Type {
	case ir.PanelStat:
		out.Options = map[string]any{"reduceOptions": map[string]any{"calcs": []string{"lastNotNull"}, "fields": "", "values": false}}
	case ir.PanelToplist:
		out.Options = map[string]any{"orientation": "horizontal", "displayMode": "basic",
			"reduceOptions": map[string]any{"calcs": []string{"lastNotNull"}, "values": true, "limit": 10}}
	case ir.PanelTable:
		out.Options = map[string]any{"showHeader": true}
	}
	return out
}

// datasourceVariables adds the Loki and Tempo data source variables after
// the Prometheus one when a panel uses them.
func (w *writer) datasourceVariables(vs []variable) []variable {
	var extra []variable
	if w.usesLoki {
		extra = append(extra, variable{Name: lokiVariable, Label: "Loki data source", Type: "datasource", Query: "loki", Refresh: 1})
	}
	if w.usesTempo {
		extra = append(extra, variable{Name: tempoVariable, Label: "Tempo data source", Type: "datasource", Query: "tempo", Refresh: 1})
	}
	if len(extra) == 0 {
		return vs
	}
	return append(append(vs[:1:1], extra...), vs[1:]...)
}
