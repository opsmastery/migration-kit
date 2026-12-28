package datadog

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/opsmastery/migration-kit/internal/grade"
	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/lang"
)

// Note codes written for dashboards and panels.
const (
	noteWidgetUnsupported = "WIDGET_UNSUPPORTED"
	noteDisplayDropped    = "DISPLAY_OPTIONS_DROPPED"
	noteUnitDropped       = "UNIT_DROPPED"
	noteToplist           = "TOPLIST_TOP_N"
	noteAggregator        = "SCALAR_AGGREGATOR"
	noteFormulaError      = "FORMULA_PARSE_ERROR"
	noteVariableNoPrefix  = "TEMPLATE_VARIABLE_NO_PREFIX"
	notePanelSummary      = "PANEL_GRADES"
	// noteEventQuery marks a widget query that reads logs or spans. Only
	// the Grafana writer translates it (to LogQL or TraceQL).
	noteEventQuery = "EVENT_QUERY"
	// noteEventMixed: a widget mixes metric queries with log or span
	// queries, or combines them in a formula.
	noteEventMixed = "EVENT_QUERY_MIXED"
	// noteEventVariable: a log or span search uses a template variable.
	noteEventVariable = "EVENT_TEMPLATE_VARIABLE"
)

// Widget is one dashboard widget as GET /api/v1/dashboard/{id} returns it.
type Widget struct {
	Definition WidgetDefinition `json:"definition"`
	Layout     *struct {
		X      int `json:"x"`
		Y      int `json:"y"`
		Width  int `json:"width"`
		Height int `json:"height"`
	} `json:"layout,omitempty"`
}

// WidgetDefinition holds the widget fields the reader uses. Requests is raw
// because its shape differs by widget type (an object for host maps).
type WidgetDefinition struct {
	Type               string          `json:"type"`
	Title              string          `json:"title,omitempty"`
	Requests           json.RawMessage `json:"requests,omitempty"`
	Widgets            []Widget        `json:"widgets,omitempty"`
	Content            string          `json:"content,omitempty"`
	Text               string          `json:"text,omitempty"`
	CustomUnit         string          `json:"custom_unit,omitempty"`
	Markers            json.RawMessage `json:"markers,omitempty"`
	Yaxis              json.RawMessage `json:"yaxis,omitempty"`
	ConditionalFormats json.RawMessage `json:"conditional_formats,omitempty"`
	// AlertID is the monitor an alert_graph or alert_value widget shows.
	AlertID string `json:"alert_id,omitempty"`
	// SLOID is the SLO an slo widget shows.
	SLOID string `json:"slo_id,omitempty"`
	// Query, Indexes and Columns are a log_stream widget's search, log
	// indexes and columns. Query is raw: other widget types use the key
	// with other shapes.
	Query   json.RawMessage `json:"query,omitempty"`
	Indexes []string        `json:"indexes,omitempty"`
	Columns []string        `json:"columns,omitempty"`
}

type widgetRequest struct {
	Q        string        `json:"q,omitempty"`
	Queries  []widgetQuery `json:"queries,omitempty"`
	Formulas []struct {
		Formula      string `json:"formula"`
		NumberFormat *struct {
			Unit *struct {
				UnitName string `json:"unit_name"`
			} `json:"unit"`
		} `json:"number_format,omitempty"`
	} `json:"formulas,omitempty"`
	Aggregator         string          `json:"aggregator,omitempty"`
	ConditionalFormats json.RawMessage `json:"conditional_formats,omitempty"`
}

// widgetQuery is one formula-style query. Metric queries carry Query;
// event queries (logs, spans, rum) carry Search, Compute and GroupBy.
type widgetQuery struct {
	Name       string   `json:"name"`
	DataSource string   `json:"data_source"`
	Query      string   `json:"query,omitempty"`
	Indexes    []string `json:"indexes,omitempty"`
	Search     *struct {
		Query string `json:"query"`
	} `json:"search,omitempty"`
	Compute *struct {
		Aggregation string `json:"aggregation"`
		Metric      string `json:"metric,omitempty"`
	} `json:"compute,omitempty"`
	GroupBy []struct {
		Facet string `json:"facet"`
	} `json:"group_by,omitempty"`
}

// eventSources maps widget data sources the reader translates to the
// source name of Datadog's monitor syntax.
var eventSources = map[string]string{"logs": lang.SourceLogs, "spans": lang.SourceTraceAnalytics}

// text is the query as a reviewer reads it. Event queries have no single
// query string, so one is composed. Log and span queries use monitor syntax
// without a window, which lang.ParseDatadogEventQuery reads:
// logs("search").index("*").rollup("count").by("service"). Other sources
// use source("search").compute(agg metric).by(facets).
func (q widgetQuery) text() string {
	if q.Query != "" || q.Search == nil {
		return q.Query
	}
	if e := q.event(); e != nil {
		return e.text(e.search)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s(%q)", q.DataSource, q.Search.Query)
	if q.Compute != nil {
		c := q.Compute.Aggregation
		if q.Compute.Metric != "" {
			c += " " + q.Compute.Metric
		}
		fmt.Fprintf(&b, ".compute(%s)", c)
	}
	if len(q.GroupBy) > 0 {
		var fs []string
		for _, g := range q.GroupBy {
			fs = append(fs, g.Facet)
		}
		fmt.Fprintf(&b, ".by(%s)", strings.Join(fs, ","))
	}
	return b.String()
}

// eventParts are the parts of a log or span widget query. They are kept
// apart so a template variable is resolved in the search alone, never in
// the text composed around it.
type eventParts struct {
	source       string // source name of the monitor syntax
	search       string
	indexes      []string
	agg, measure string
	by           []string
}

// text writes the parts in monitor syntax, with search in place of the
// search as the widget holds it.
func (e eventParts) text(search string) string {
	return eventText(e.source, search, e.indexes, e.agg, e.measure, e.by)
}

// event returns the parts of a log or span query, or nil for a query of
// another kind.
func (q widgetQuery) event() *eventParts {
	src, ok := eventSources[q.DataSource]
	if !ok || q.Query != "" || q.Search == nil {
		return nil
	}
	e := &eventParts{source: src, search: q.Search.Query, indexes: q.Indexes, agg: "count"}
	for _, g := range q.GroupBy {
		e.by = append(e.by, g.Facet)
	}
	if q.Compute != nil {
		e.agg, e.measure = q.Compute.Aggregation, q.Compute.Metric
	}
	return e
}

// eventText writes a log or span query in monitor syntax. agg is empty for
// a log list, which has no aggregate.
func eventText(src, search string, indexes []string, agg, measure string, by []string) string {
	args := func(vs ...string) string {
		qs := make([]string, len(vs))
		for i, v := range vs {
			qs[i] = searchQuote(v)
		}
		return strings.Join(qs, ",")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s(%s)", src, args(search))
	if len(indexes) > 0 {
		fmt.Fprintf(&b, ".index(%s)", args(indexes...))
	}
	if agg != "" {
		if measure != "" {
			fmt.Fprintf(&b, ".rollup(%s)", args(agg, measure))
		} else {
			fmt.Fprintf(&b, ".rollup(%s)", args(agg))
		}
	}
	if len(by) > 0 {
		fmt.Fprintf(&b, ".by(%s)", args(by...))
	}
	return b.String()
}

// searchQuote quotes s the way the monitor syntax reads strings: double
// quotes, with backslash escapes for quotes and backslashes.
func searchQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// TemplateVariable is a dashboard template variable.
type TemplateVariable struct {
	Name     string   `json:"name"`
	Prefix   string   `json:"prefix,omitempty"`
	Default  string   `json:"default,omitempty"`
	Defaults []string `json:"defaults,omitempty"`
}

// dashboardDetail fetches one dashboard with its widgets.
func (c *Client) dashboardDetail(ctx context.Context, id string) (Dashboard, error) {
	var d Dashboard
	if err := c.getJSON(ctx, "/api/v1/dashboard/"+url.PathEscape(id), nil, &d); err != nil {
		return Dashboard{}, err
	}
	return d, nil
}

// panelTypes maps Datadog widget types to IR panel types. Types not listed
// are unsupported.
var panelTypes = map[string]ir.PanelType{
	"timeseries":   ir.PanelTimeseries,
	"query_value":  ir.PanelStat,
	"query_table":  ir.PanelTable,
	"toplist":      ir.PanelToplist,
	"heatmap":      ir.PanelHeatmap,
	"distribution": ir.PanelDistribution,
	"note":         ir.PanelText,
	"free_text":    ir.PanelText,
	"group":        ir.PanelGroup,
	"log_stream":   ir.PanelLogs,
}

// units maps Datadog unit names to the IR's UCUM-style units.
var units = map[string]string{
	"%": "%", "percent": "%", "percent_nano": "%",
	"byte": "By", "bytes": "By", "b": "By",
	"second": "s", "seconds": "s", "s": "s",
	"millisecond": "ms", "milliseconds": "ms", "ms": "ms",
	"request": "{req}/s", "req/s": "{req}/s",
}

type panelBuilder struct {
	vars    map[string]string // variable name → tag prefix
	queries []ir.Query        // every query, for Asset.Queries
	gridW   int
}

// dashboardPanels converts widgets to IR panels and returns them with the
// flat list of their queries.
func dashboardPanels(d Dashboard) ([]ir.Panel, []ir.Variable, []ir.Query) {
	b := &panelBuilder{vars: map[string]string{}, gridW: 12}
	var vars []ir.Variable
	for _, v := range d.TemplateVariables {
		def := v.Default
		if def == "" && len(v.Defaults) > 0 {
			def = v.Defaults[0]
		}
		vars = append(vars, ir.Variable{Name: v.Name, Label: v.Prefix, Default: def})
		b.vars[v.Name] = v.Prefix
	}
	if d.LayoutType == "free" {
		for _, w := range d.Widgets {
			if w.Layout != nil && w.Layout.X+w.Layout.Width > b.gridW {
				b.gridW = w.Layout.X + w.Layout.Width
			}
		}
	}
	panels := b.widgets(d.Widgets)
	return panels, vars, b.queries
}

func (b *panelBuilder) widgets(ws []Widget) []ir.Panel {
	var out []ir.Panel
	for _, w := range ws {
		out = append(out, b.widget(w))
	}
	return out
}

func (b *panelBuilder) widget(w Widget) ir.Panel {
	def := w.Definition
	p := ir.Panel{Title: def.Title, Source: def.Type}
	if w.Layout != nil {
		p.Layout = &ir.Layout{X: w.Layout.X, Y: w.Layout.Y, Width: w.Layout.Width, Height: w.Layout.Height, GridWidth: b.gridW}
	}
	pt, ok := panelTypes[def.Type]
	if !ok {
		p.Type = ir.PanelUnsupported
		p.Grade = ir.GradeManual
		p.Notes = append(p.Notes, ir.Note{Code: noteWidgetUnsupported, Message: fmt.Sprintf("The %s widget has no open-format equivalent yet; rebuild it by hand.", def.Type)})
		return p
	}
	p.Type = pt
	switch pt {
	case ir.PanelText:
		p.Text = def.Content
		if p.Text == "" {
			p.Text = def.Text
		}
		p.Grade = ir.GradeExact
		return p
	case ir.PanelLogs:
		b.logStream(&p, def)
		return p
	case ir.PanelGroup:
		p.Panels = b.widgets(def.Widgets)
		var gs []ir.Grade
		for _, c := range p.Panels {
			gs = append(gs, c.Grade)
		}
		p.Grade = ir.GradeExact
		if len(gs) > 0 {
			if g, err := grade.Worst(gs...); err == nil {
				p.Grade = g
			}
		}
		return p
	}

	if len(def.Markers) > 0 || len(def.Yaxis) > 0 || len(def.ConditionalFormats) > 0 {
		p.Notes = append(p.Notes, ir.Note{Code: noteDisplayDropped, Message: "Markers, axis settings or conditional formats are not carried over."})
	}
	if def.CustomUnit != "" {
		b.setUnit(&p, def.CustomUnit)
	}

	var reqs []widgetRequest
	if err := json.Unmarshal(def.Requests, &reqs); err != nil || len(reqs) == 0 {
		p.Grade = ir.GradeManual
		p.Notes = append(p.Notes, ir.Note{Code: noteNoQuery, Message: "The widget has no metric requests the reader understands."})
		return p
	}

	manual := false
	names := map[string]bool{}
	n := 0
	for _, r := range reqs {
		if r.Aggregator != "" && r.Aggregator != "avg" && pt != ir.PanelTimeseries {
			p.Notes = append(p.Notes, ir.Note{Code: noteAggregator, Message: fmt.Sprintf("The widget reduces each series with %s; the target panel's reducer must be set to match.", r.Aggregator)})
		}
		if len(r.ConditionalFormats) > 0 && !hasNote(p.Notes, noteDisplayDropped) {
			p.Notes = append(p.Notes, ir.Note{Code: noteDisplayDropped, Message: "Conditional formats are not carried over."})
		}
		for _, q := range splitTopLevel(r.Q) {
			n++
			name := fmt.Sprintf("q%d", n)
			if !b.addQuery(&p, names, name, "metrics", q, nil) {
				manual = true
			}
		}
		for _, q := range r.Queries {
			if !b.addQuery(&p, names, q.Name, q.DataSource, q.text(), q.event()) {
				manual = true
			}
		}
		for _, f := range r.Formulas {
			p.Formulas = append(p.Formulas, f.Formula)
			if f.NumberFormat != nil && f.NumberFormat.Unit != nil {
				b.setUnit(&p, f.NumberFormat.Unit.UnitName)
			}
		}
	}

	if !manual && b.checkEventPanel(&p) {
		manual = true
	}
	// Formulas must parse over the panel's queries. A panel of log or span
	// queries was checked above.
	if isEventPanel(p) {
		p.Formulas = eventFormulas(p)
	}
	exprs := map[string]*ir.Expr{}
	for _, q := range p.Queries {
		exprs[q.Name] = q.Query.Expr
	}
	for _, f := range p.Formulas {
		if manual || isEventPanel(p) {
			break // a query already failed and was noted, or no expression
		}
		if _, err := lang.ParseDatadogFormula(f, exprs); err != nil {
			manual = true
			p.Notes = append(p.Notes, ir.Note{Code: noteFormulaError, Message: err.Error()})
		}
	}
	switch {
	case manual:
		p.Grade = ir.GradeManual
	case len(p.Queries) == 0:
		p.Grade = ir.GradeManual
		p.Notes = append(p.Notes, ir.Note{Code: noteNoQuery, Message: "The widget has no query."})
	default:
		p.Grade = ir.GradeApproximate
	}
	return p
}

func hasNote(ns []ir.Note, code string) bool {
	for _, n := range ns {
		if n.Code == code {
			return true
		}
	}
	return false
}

func (b *panelBuilder) setUnit(p *ir.Panel, unit string) {
	if u, ok := units[strings.ToLower(strings.TrimSpace(unit))]; ok {
		p.Unit = u
		return
	}
	p.Notes = append(p.Notes, ir.Note{Code: noteUnitDropped, Message: fmt.Sprintf("Unit %q has no mapping and was dropped.", unit)})
}

var topRE = regexp.MustCompile(`^top\((.*),\s*(\d+)\s*,\s*'(\w+)'\s*,\s*'(\w+)'\s*\)$`)

// addQuery parses one query into the panel. It reports false when the query
// cannot be translated, after recording why. ev holds the parts of a log or
// span query that text was composed from.
func (b *panelBuilder) addQuery(p *ir.Panel, names map[string]bool, name, source, text string, ev *eventParts) bool {
	if names[name] || name == "" {
		p.Notes = append(p.Notes, ir.Note{Code: noteFormulaError, Message: fmt.Sprintf("Query name %q is missing or used twice in this widget.", name)})
		return false
	}
	names[name] = true
	q := ir.Query{Language: "datadog-query", Text: text, Signal: ir.SignalMetrics}
	if _, ok := eventSources[source]; ok {
		return b.addEventQuery(p, name, source, text, ev)
	}
	if source != "metrics" && source != "" {
		q.Signal = map[string]ir.Signal{"logs": ir.SignalLogs, "spans": ir.SignalTraces}[source]
		if q.Signal == "" {
			q.Signal = ir.Signal(source)
		}
		p.Queries = append(p.Queries, ir.PanelQuery{Name: name, Query: q})
		b.queries = append(b.queries, q)
		p.Notes = append(p.Notes, ir.Note{Code: noteNotMetric, Message: fmt.Sprintf("Query %s reads %s, which is not translated to PromQL.", name, source)})
		return false
	}
	text = strings.TrimSpace(text)
	if m := topRE.FindStringSubmatch(text); m != nil && p.Type == ir.PanelToplist {
		text = m[1]
		p.Notes = append(p.Notes, ir.Note{Code: noteToplist, Message: fmt.Sprintf("top(%s, %s, %s) was unwrapped; the panel shows every series and must be limited to the top %s by %s.", "...", m[2], m[3], m[2], m[3])})
	}
	resolved, ok := b.resolveVariables(text)
	if !ok {
		q.Text = text
		p.Queries = append(p.Queries, ir.PanelQuery{Name: name, Query: q})
		b.queries = append(b.queries, q)
		p.Notes = append(p.Notes, ir.Note{Code: noteVariableNoPrefix, Message: fmt.Sprintf("Query %s uses a template variable without a tag prefix, so it cannot become a label matcher.", name)})
		return false
	}
	q.Text = resolved
	expr, err := lang.ParseDatadogQuery(resolved)
	if err != nil {
		p.Queries = append(p.Queries, ir.PanelQuery{Name: name, Query: q})
		b.queries = append(b.queries, q)
		p.Notes = append(p.Notes, ir.Note{Code: noteParseError, Message: fmt.Sprintf("Query %s could not be parsed: %v", name, err)})
		return false
	}
	q.Expr = expr
	p.Queries = append(p.Queries, ir.PanelQuery{Name: name, Query: q})
	b.queries = append(b.queries, q)
	return true
}

var bareVarRE = regexp.MustCompile(`([{,]\s*)\$([A-Za-z_][A-Za-z0-9_]*)(\s*[,}])`)

// resolveVariables rewrites a bare $var in a scope to prefix:$var. It
// reports false when a variable has no prefix.
func (b *panelBuilder) resolveVariables(q string) (string, bool) {
	ok := true
	// Repeat: adjacent matches share a delimiter, so one pass can miss one.
	for i := 0; i < 4; i++ {
		next := bareVarRE.ReplaceAllStringFunc(q, func(m string) string {
			sub := bareVarRE.FindStringSubmatch(m)
			prefix := b.vars[sub[2]]
			if prefix == "" {
				ok = false
				return m
			}
			return sub[1] + prefix + ":$" + sub[2] + sub[3]
		})
		if next == q {
			break
		}
		q = next
	}
	return q, ok
}

// splitTopLevel splits a classic multi-query string on commas outside
// braces, brackets and quotes.
func splitTopLevel(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var out []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '(' || c == '{' || c == '[':
			depth++
		case c == ')' || c == '}' || c == ']':
			depth--
		case c == ',' && depth == 0:
			out = append(out, strings.TrimSpace(s[start:i]))
			start = i + 1
		}
	}
	return append(out, strings.TrimSpace(s[start:]))
}

// gradeDashboard sets the asset grade to its worst panel and summarises the
// panel grades in a note.
func gradeDashboard(asset *ir.Asset) {
	counts := map[ir.Grade]int{}
	var gs []ir.Grade
	var codes []string
	codeCount := map[string]int{}
	codeFirst := map[string]string{}
	var walk func([]ir.Panel)
	walk = func(ps []ir.Panel) {
		for _, p := range ps {
			if p.Type == ir.PanelGroup {
				walk(p.Panels)
				continue
			}
			counts[p.Grade]++
			gs = append(gs, p.Grade)
			seen := map[string]bool{}
			for _, n := range p.Notes {
				if seen[n.Code] {
					continue
				}
				seen[n.Code] = true
				if codeCount[n.Code] == 0 {
					codes = append(codes, n.Code)
					codeFirst[n.Code] = fmt.Sprintf("%q: %s", p.Title, n.Message)
				}
				codeCount[n.Code]++
			}
		}
	}
	walk(asset.Panels)
	// Roll panel notes up to the dashboard, once per code, so reports
	// count them.
	defer func() {
		for _, c := range codes {
			addNote(asset, c, fmt.Sprintf("%d panel(s). First, %s", codeCount[c], codeFirst[c]))
		}
	}()
	if len(gs) == 0 {
		asset.Grade = ir.GradeManual
		addNote(asset, noteNoQuery, "The dashboard has no widgets.")
		return
	}
	g, err := grade.Worst(gs...)
	if err != nil {
		g = ir.GradeManual
	}
	asset.Grade = g
	addNote(asset, notePanelSummary, fmt.Sprintf("%d panels: %d exact, %d approximate, %d manual. The dashboard is graded by its worst panel.",
		len(gs), counts[ir.GradeExact], counts[ir.GradeApproximate], counts[ir.GradeManual]))
	if g != ir.GradeManual && counts[ir.GradeApproximate] > 0 {
		addNote(asset, noteParsedPartial, "All metric queries parsed into the IR, but no translation has been checked against a target yet.")
	}
}

// addEventQuery adds a query that reads logs or spans. It parses the query
// so a search the translators cannot read is caught here; the panel stays
// approximate, and only the Grafana writer translates it. ev holds the
// parts text was composed from: template variables are resolved in its
// search. The stored text is the source text unless every variable in it
// was resolved.
func (b *panelBuilder) addEventQuery(p *ir.Panel, name, source, text string, ev *eventParts) bool {
	signal := map[string]ir.Signal{"logs": ir.SignalLogs, "spans": ir.SignalTraces}[source]
	stored, why := text, ""
	switch {
	case ev != nil:
		var search string
		if search, why = b.resolveEventVariables(*ev); why == "" {
			stored = ev.text(search)
		}
	case strings.Contains(text, "$"):
		why = "the query is given as text, not as a search, and holds a $"
	}
	m, err := lang.ParseDatadogEventQuery(stored)
	if err == nil && why == "" {
		why = eventVariableProblem(m.Query)
	}
	if err != nil || why != "" {
		stored = text
	}
	q := ir.Query{Language: "datadog-query", Text: stored, Signal: signal}
	p.Queries = append(p.Queries, ir.PanelQuery{Name: name, Query: q})
	b.queries = append(b.queries, q)
	if err != nil {
		p.Notes = append(p.Notes, ir.Note{Code: noteParseError, Message: fmt.Sprintf("Query %s could not be parsed: %v", name, err)})
		return false
	}
	if why != "" {
		p.Notes = append(p.Notes, ir.Note{Code: noteEventVariable, Message: fmt.Sprintf("Query %s searches with a template variable that is not carried into LogQL or TraceQL: %s.", name, why)})
		return false
	}
	target := map[string]string{
		"logs":  "The Grafana and Perses writers translate it to LogQL (Loki).",
		"spans": "The Grafana writer translates it to TraceQL (Tempo); Perses keeps the panel as text.",
	}[source]
	p.Notes = append(p.Notes, ir.Note{Code: noteEventQuery, Message: fmt.Sprintf("Query %s reads %s. %s", name, source, target)})
	return true
}

var (
	// eventVarRE matches a word that is a whole template variable, with an
	// optional .value.
	eventVarRE = regexp.MustCompile(`^\$([A-Za-z_][A-Za-z0-9_]*)(\.value)?$`)
	// plainKeyRE matches a tag or attribute name that reads back as one
	// search key.
	plainKeyRE = regexp.MustCompile(`^@?[A-Za-z_][A-Za-z0-9_./-]*$`)
)

// resolveEventVariables rewrites the template variables of a log or span
// search, word by word as the search parser reads it: a bare $env, which
// Datadog expands to the variable's tag and value, becomes env:$env with
// the variable's prefix, and a value $env.value or $env on a key becomes
// $env. It returns why, and no search, when a $ stands anywhere a variable
// is not carried: in a quoted phrase or value, a key, a range or
// comparison, part of a word, the group-by or the measure; when the
// variable is not defined or its prefix is not a search key; and for a bare
// $env.value. A search that does not parse is returned as it is, for the
// caller to report.
func (b *panelBuilder) resolveEventVariables(e eventParts) (string, string) {
	for _, g := range e.by {
		if strings.Contains(g, "$") {
			return "", fmt.Sprintf("the group-by %s holds a $, and a variable that picks what to group by is not carried", g)
		}
	}
	if strings.Contains(e.measure, "$") {
		return "", fmt.Sprintf("the measure %s holds a $", e.measure)
	}
	toks, err := lang.ScanDatadogSearch(e.search)
	if err != nil {
		return e.search, ""
	}
	inWords := 0
	for _, t := range toks {
		inWords += strings.Count(e.search[t.Start:t.End], "$")
	}
	if inWords != strings.Count(e.search, "$") {
		return "", "a $ stands outside the words of the search"
	}
	var out strings.Builder
	last := 0
	for _, t := range toks {
		word := e.search[t.Start:t.End]
		if !strings.Contains(word, "$") {
			continue
		}
		m := eventVarRE.FindStringSubmatch(word)
		whole := m != nil && (t.Kind == lang.SearchWord || t.Kind == lang.SearchValue || t.Kind == lang.SearchGroupValue)
		if !whole {
			switch t.Kind {
			case lang.SearchPhrase:
				return "", fmt.Sprintf("the quoted phrase %s holds a $", word)
			case lang.SearchQuotedValue:
				return "", fmt.Sprintf("the quoted value %s of %s holds a $", word, t.Key)
			case lang.SearchKey:
				return "", fmt.Sprintf("the key %s holds a $", word)
			case lang.SearchRangeBound, lang.SearchComparisonValue:
				return "", fmt.Sprintf("%s stands in a range or comparison on %s", word, t.Key)
			}
			return "", fmt.Sprintf("%q is not a whole value of a key", word)
		}
		name, dotValue := m[1], m[2] != ""
		prefix, defined := b.vars[name]
		if !defined {
			return "", fmt.Sprintf("$%s is not a template variable of the dashboard", name)
		}
		var repl string
		switch {
		case t.Kind == lang.SearchValue:
			repl = "$" + name
		case t.Kind == lang.SearchGroupValue && !dotValue:
			return "", fmt.Sprintf("$%s among the values of %s:(...) has no .value; Datadog documents $%s as the tag with its value, and $%s.value as the value", name, t.Key, name, name)
		case t.Kind == lang.SearchGroupValue:
			repl = "$" + name
		case dotValue:
			return "", fmt.Sprintf("%s stands alone, which searches the message text for the variable's value; a variable is carried only as a whole value of a key", word)
		case prefix == "":
			return "", fmt.Sprintf("$%s stands alone and the variable has no tag prefix", name)
		case !plainKeyRE.MatchString(prefix):
			return "", fmt.Sprintf("$%s stands alone and the variable's tag prefix %q is not a plain search key", name, prefix)
		default:
			repl = prefix + ":$" + name
		}
		out.WriteString(e.search[last:t.Start] + repl)
		last = t.End
	}
	out.WriteString(e.search[last:])
	return out.String(), ""
}

// eventVariableProblem says why a parsed search uses $ in a way that is not
// a whole-value template variable on a key, or returns "".
func eventVariableProblem(e lang.SearchExpr) string {
	switch n := e.(type) {
	case lang.SearchAnd:
		for _, p := range n.Parts {
			if why := eventVariableProblem(p); why != "" {
				return why
			}
		}
	case lang.SearchOr:
		for _, p := range n.Parts {
			if why := eventVariableProblem(p); why != "" {
				return why
			}
		}
	case lang.SearchNot:
		return eventVariableProblem(n.X)
	case lang.SearchTerm:
		if strings.Contains(n.Key, "$") {
			return fmt.Sprintf("the key %s holds a $", n.Key)
		}
		for _, v := range n.Values {
			if !strings.Contains(v, "$") {
				continue
			}
			if n.Key == "" || n.Op != ":" || n.Quoted || !lang.IsTemplateVariable(v) {
				return fmt.Sprintf("%q is not a whole value of a key", v)
			}
		}
	}
	return ""
}

// isEventPanel reports whether every query of the panel reads logs or
// spans.
func isEventPanel(p ir.Panel) bool {
	if len(p.Queries) == 0 {
		return false
	}
	for _, q := range p.Queries {
		if q.Query.Signal != ir.SignalLogs && q.Query.Signal != ir.SignalTraces {
			return false
		}
	}
	return true
}

// checkEventPanel reports true, after noting why, when a panel mixes log
// or span queries with metric queries, mixes logs with spans, or combines
// them in a formula: each target query reads one backend.
func (b *panelBuilder) checkEventPanel(p *ir.Panel) bool {
	signals := map[ir.Signal]bool{}
	for _, q := range p.Queries {
		signals[q.Query.Signal] = true
	}
	if !signals[ir.SignalLogs] && !signals[ir.SignalTraces] {
		return false
	}
	if len(signals) > 1 {
		p.Notes = append(p.Notes, ir.Note{Code: noteEventMixed, Message: "The widget mixes queries of different sources (metrics, logs, spans); each target panel query reads one backend."})
		return true
	}
	names := map[string]bool{}
	for _, q := range p.Queries {
		names[q.Name] = true
	}
	for _, f := range p.Formulas {
		if !names[strings.TrimSpace(f)] {
			p.Notes = append(p.Notes, ir.Note{Code: noteEventMixed, Message: fmt.Sprintf("Formula %q combines log or span queries; only a formula that shows one query is translated.", f)})
			return true
		}
	}
	return false
}

// eventFormulas drops formulas of an event panel that only show a query,
// in query order, when they show every query once: the panel then shows
// its queries.
func eventFormulas(p ir.Panel) []string {
	if len(p.Formulas) != len(p.Queries) {
		return p.Formulas
	}
	for i, f := range p.Formulas {
		if strings.TrimSpace(f) != p.Queries[i].Name {
			return p.Formulas
		}
	}
	return nil
}

// logStream reads a log_stream widget: one log search listed as lines.
func (b *panelBuilder) logStream(p *ir.Panel, def WidgetDefinition) {
	var search string
	if len(def.Query) > 0 {
		if err := json.Unmarshal(def.Query, &search); err != nil {
			p.Grade = ir.GradeManual
			p.Notes = append(p.Notes, ir.Note{Code: noteNoQuery, Message: "The log_stream widget's query is not a search string."})
			return
		}
	}
	if len(def.Columns) > 0 {
		p.Notes = append(p.Notes, ir.Note{Code: noteDisplayDropped, Message: fmt.Sprintf("The columns (%s) are not carried over; the panel shows whole log lines.", strings.Join(def.Columns, ", "))})
	}
	ev := &eventParts{source: lang.SourceLogs, search: search, indexes: def.Indexes}
	if b.addEventQuery(p, "a", "logs", ev.text(search), ev) {
		p.Grade = ir.GradeApproximate
		return
	}
	p.Grade = ir.GradeManual
}
