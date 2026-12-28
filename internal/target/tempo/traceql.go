// Package tempo translates Datadog span searches into TraceQL.
//
// Ported from the archived opsmastery/omk (internal/translate/traces.go).
// Datadog trace-analytics monitors get no rule: Tempo has no alerting
// ruler. Each one is graded manual with a note that carries the TraceQL span
// search and a TraceQL metrics query to build the alert on in Grafana.
//
// Like the other writers, it does no I/O and reads no clock. The output is
// checked by the conformance cases and, by hand, against Tempo's search API.
package tempo

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/opsmastery/migration-kit/internal/grade"
	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/lang"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

// Note codes the TraceQL writer adds.
const (
	NoteNoRuler            = "TRACE_MONITOR_NO_RULER"
	NoteAttributesAssumed  = "SPAN_ATTRIBUTES_ASSUMED"
	NoteStatusCodeRange    = "SPAN_STATUS_CODE_RANGE"
	NoteSearchUnsupported  = "SPAN_SEARCH_UNSUPPORTED"
	NoteRollupUnsupported  = "SPAN_ROLLUP_UNSUPPORTED"
	NoteQueryParseFailed   = "SPAN_QUERY_PARSE_ERROR"
	NoteNotATraceMonitor   = "NOT_A_TRACE_MONITOR"
	NoteDurationSeconds    = "SPAN_DURATION_SECONDS"
	httpStatusCodeAttr     = "span.http.status_code"
	httpStatusCodeOTelAttr = "span.http.response.status_code"
)

// spanAttrs maps Datadog span search keys to TraceQL intrinsics and
// OpenTelemetry resource attributes.
var spanAttrs = map[string]string{
	"service":       "resource.service.name",
	"env":           "resource.deployment.environment",
	"host":          "resource.host.name",
	"version":       "resource.service.version",
	"resource_name": "name",
	"@duration":     "duration",
	"status":        "status",
}

var errUnsupported = errors.New("tempo: unsupported")

// Options change how a search is translated.
type Options struct {
	// Variables writes a whole-value dashboard template variable, such as
	// service:$service, as a Grafana regex-formatted variable in a backtick
	// string. Without it a $ value is a literal, as it is in a monitor.
	Variables bool
}

type builder struct {
	opts     Options
	notes    []ir.Note
	blockers []ir.Note
}

func (b *builder) note(code, format string, args ...any) {
	n := ir.Note{Code: code, Message: fmt.Sprintf(format, args...)}
	for _, have := range b.notes {
		if have == n {
			return
		}
	}
	b.notes = append(b.notes, n)
}

func (b *builder) unsupported(code, format string, args ...any) error {
	b.blockers = append(b.blockers, ir.Note{Code: code, Message: fmt.Sprintf(format, args...)})
	return errUnsupported
}

// Search is a translated span search.
type Search struct {
	// Query is the TraceQL span set, such as { resource.service.name = "web" }.
	Query    string
	Notes    []ir.Note
	Blockers []ir.Note
}

// TranslateSearch translates a parsed Datadog span search to TraceQL.
func TranslateSearch(e lang.SearchExpr) Search {
	return TranslateSearchWith(e, Options{})
}

// TranslateSearchWith is TranslateSearch with options.
func TranslateSearchWith(e lang.SearchExpr, o Options) Search {
	b := &builder{opts: o}
	if e == nil {
		return Search{Query: "{ }"}
	}
	cond, err := b.cond(e, false, true)
	if err != nil {
		return Search{Blockers: b.blockers}
	}
	return Search{Query: "{ " + cond + " }", Notes: b.notes}
}

func (b *builder) cond(e lang.SearchExpr, neg, top bool) (string, error) {
	switch n := e.(type) {
	case lang.SearchAnd:
		if neg {
			return "", b.unsupported(NoteSearchUnsupported, "NOT over a group of span conditions has no TraceQL equivalent.")
		}
		return b.join(n.Parts, " && ", top)
	case lang.SearchOr:
		if neg {
			return "", b.unsupported(NoteSearchUnsupported, "NOT over a group of span conditions has no TraceQL equivalent.")
		}
		return b.join(n.Parts, " || ", top)
	case lang.SearchNot:
		return b.cond(n.X, !neg, top)
	case lang.SearchTerm:
		return b.term(n, neg)
	}
	return "", b.unsupported(NoteSearchUnsupported, "Unsupported span search construct %T.", e)
}

func (b *builder) join(parts []lang.SearchExpr, sep string, top bool) (string, error) {
	var out []string
	for _, p := range parts {
		c, err := b.cond(p, false, false)
		if err != nil {
			return "", err
		}
		out = append(out, c)
	}
	joined := strings.Join(out, sep)
	if !top {
		joined = "(" + joined + ")"
	}
	return joined, nil
}

// statusPrefix matches a status code wildcard such as 5* or 50*.
var statusPrefix = regexp.MustCompile(`^([1-5][0-9]?)\*$`)

func (b *builder) term(t lang.SearchTerm, neg bool) (string, error) {
	if t.Key == "" {
		return "", b.unsupported(NoteSearchUnsupported, "Free-text span search has no TraceQL equivalent.")
	}
	if t.Key == "operation_name" {
		return "", b.unsupported(NoteSearchUnsupported, "Datadog operation names have no OpenTelemetry equivalent; filter on the span name or kind instead.")
	}
	attr, known := spanAttrs[t.Key]
	if !known {
		if strings.HasPrefix(t.Key, "@") {
			attr = "span." + strings.TrimPrefix(t.Key, "@")
		} else {
			attr = "span." + t.Key
			b.note(NoteAttributesAssumed, "Tag %s is assumed to be the span attribute %s.", t.Key, attr)
		}
	}
	if strings.HasPrefix(attr, "resource.") {
		newer := ""
		if t.Key == "env" {
			newer = "; newer semantic conventions name it deployment.environment.name"
		}
		b.note(NoteAttributesAssumed, "Datadog %s became the OpenTelemetry resource attribute %s%s.", t.Key, attr, newer)
	}
	hasVar, variablePattern := false, ""
	if b.opts.Variables && t.Op == ":" {
		for _, v := range t.Values {
			if lang.IsTemplateVariable(v) {
				hasVar = true
			}
		}
	}
	if hasVar {
		// A regex never matches a status, a duration or an integer, and no
		// other form holds one value, several and All alike.
		if attr == "status" || attr == "duration" || attr == httpStatusCodeAttr || attr == httpStatusCodeOTelAttr {
			return "", b.unsupported(NoteSearchUnsupported, "%s is not a string attribute in TraceQL, so the template variable in %s:%s cannot become a regex match.", attr, t.Key, strings.Join(t.Values, ","))
		}
		// Grafana's regex format puts one backslash before each regex
		// character of a selected value. Tempo takes \. in a backtick
		// string and refuses it in a double-quoted one.
		variablePattern = b.valuesPattern(t.Values)
		if strings.Contains(variablePattern, "`") {
			return "", b.unsupported(NoteSearchUnsupported, "A value of %s holds a backtick next to a template variable; the variable needs a backtick string, which cannot hold one.", t.Key)
		}
		for _, v := range t.Values {
			if !lang.IsTemplateVariable(v) {
				continue
			}
			msg := fmt.Sprintf("Search %s:%s uses a dashboard template variable; it was written as a regex match on ${%s:regex} in a backtick string, which Grafana fills in with the selected values, regex-escaped, or with .* for All.", t.Key, v, v[1:])
			if neg {
				msg += " The match is negated: with All selected it matches nothing."
			}
			msg += " A selected value that holds a backtick breaks the query. The variable lists its values from Prometheus."
			if strings.HasPrefix(attr, "span.") {
				msg += fmt.Sprintf(" A regex matches string attributes only: if %s is a number on your spans, the panel shows nothing.", attr)
			}
			b.note(prometheus.NoteTemplateVariable, "%s", msg)
		}
	}
	if attr == "status" {
		return b.status(t, neg)
	}
	if attr == httpStatusCodeAttr {
		b.note(NoteAttributesAssumed, "@http.status_code became %s; newer OpenTelemetry semantic conventions name it %s.", httpStatusCodeAttr, httpStatusCodeOTelAttr)
	}
	switch t.Op {
	case ":":
		if attr == httpStatusCodeAttr && len(t.Values) == 1 {
			if m := statusPrefix.FindStringSubmatch(t.Values[0]); m != nil {
				return b.statusRange(attr, m[1], neg), nil
			}
		}
		eq, re := "=", "=~"
		if neg {
			eq, re = "!=", "!~"
		}
		if hasVar {
			return attr + " " + re + " `" + variablePattern + "`", nil
		}
		if len(t.Values) > 1 || lang.HasWildcard(t.Values[0]) {
			return attr + " " + re + " " + quote(b.valuesPattern(t.Values)), nil
		}
		return attr + " " + eq + " " + value(attr, t.Values[0]), nil
	case ">", ">=", "<", "<=":
		op := t.Op
		if neg {
			op = map[string]string{">": "<=", ">=": "<", "<": ">=", "<=": ">"}[op]
		}
		return attr + " " + op + " " + value(attr, t.Values[0]), nil
	case "range":
		lo, hi := value(attr, t.Values[0]), value(attr, t.Values[1])
		if neg {
			return "(" + attr + " < " + lo + " || " + attr + " > " + hi + ")", nil
		}
		return attr + " >= " + lo + " && " + attr + " <= " + hi, nil
	}
	return "", b.unsupported(NoteSearchUnsupported, "Unsupported comparison %s.", t.Op)
}

// statusRange turns a status code wildcard into a numeric range: status
// codes are integers in OpenTelemetry, and a regex never matches an integer
// attribute in TraceQL.
func (b *builder) statusRange(attr, prefix string, neg bool) string {
	scale := 100
	if len(prefix) == 2 {
		scale = 10
	}
	n, _ := strconv.Atoi(prefix)
	lo, hi := n*scale, (n+1)*scale
	b.note(NoteStatusCodeRange, "The status code wildcard %s* became the range %d to %d, since OpenTelemetry records status codes as integers.", prefix, lo, hi-1)
	if neg {
		return fmt.Sprintf("(%s < %d || %s >= %d)", attr, lo, attr, hi)
	}
	return fmt.Sprintf("%s >= %d && %s < %d", attr, lo, attr, hi)
}

func (b *builder) status(t lang.SearchTerm, neg bool) (string, error) {
	if neg && len(t.Values) > 1 {
		return "", b.unsupported(NoteSearchUnsupported, "A negated list of span statuses is not supported.")
	}
	var conds []string
	for _, v := range t.Values {
		isErr := false
		switch strings.ToLower(v) {
		case "error":
			isErr = true
		case "ok", "info":
		default:
			return "", b.unsupported(NoteSearchUnsupported, "The span status %q has no TraceQL equivalent.", v)
		}
		if isErr != neg {
			conds = append(conds, "status = error")
		} else {
			conds = append(conds, "status != error")
		}
	}
	if len(conds) > 1 {
		return "(" + strings.Join(conds, " || ") + ")", nil
	}
	return conds[0], nil
}

// valuesPattern is an alternation regex with * wildcards as .*. A template
// variable becomes Grafana's ${name:regex}.
func (b *builder) valuesPattern(vals []string) string {
	parts := make([]string, len(vals))
	for i, v := range vals {
		if b.opts.Variables && lang.IsTemplateVariable(v) {
			parts[i] = "${" + v[1:] + ":regex}"
			continue
		}
		ps := strings.Split(v, "*")
		for j, p := range ps {
			ps[j] = regexp.QuoteMeta(p)
		}
		parts[i] = strings.Join(ps, ".*")
	}
	return strings.Join(parts, "|")
}

// value writes a TraceQL literal: numbers and durations bare, strings
// quoted. A bare number for duration is nanoseconds, as Datadog stores it.
func value(attr, v string) string {
	_, numErr := strconv.ParseFloat(v, 64)
	if attr == "duration" {
		if numErr == nil {
			return v + "ns"
		}
		return v
	}
	if numErr == nil {
		return v
	}
	return quote(v)
}

func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

var pcRollup = regexp.MustCompile(`^pc([1-9][0-9]?(\.[0-9]+)?)$`)

// MetricsQuery is the TraceQL metrics query for a trace monitor's
// aggregate: count (spans per step) or a percentile of duration.
func MetricsQuery(m *lang.EventMonitor, search string) (string, error) {
	var by string
	if len(m.By) > 0 {
		var attrs []string
		for _, g := range m.By {
			a, ok := spanAttrs[g]
			if !ok {
				a = "span." + strings.TrimPrefix(g, "@")
			}
			attrs = append(attrs, a)
		}
		by = " by (" + strings.Join(attrs, ", ") + ")"
	}
	switch m.Rollup {
	case "count":
		return search + " | count_over_time()" + by, nil
	case "median":
		if m.Measure == "@duration" {
			return search + " | quantile_over_time(duration, 0.5)" + by, nil
		}
	default:
		if pc := pcRollup.FindStringSubmatch(m.Rollup); pc != nil && m.Measure == "@duration" {
			n, _ := strconv.ParseFloat(pc[1], 64)
			return search + " | quantile_over_time(duration, " + strconv.FormatFloat(n/100, 'f', -1, 64) + ")" + by, nil
		}
	}
	return "", fmt.Errorf("the rollup %s %s has no TraceQL metrics equivalent here", m.Rollup, m.Measure)
}

// IsTraceMonitor reports whether a monitor asset's query is a
// trace-analytics(...) monitor query.
func IsTraceMonitor(a ir.Asset) bool {
	if a.Kind != ir.KindMonitor || len(a.Queries) != 1 {
		return false
	}
	m, err := lang.ParseDatadogEventMonitor(a.Queries[0].Text)
	if errors.Is(err, lang.ErrNotEventMonitor) {
		return false
	}
	return err != nil || m.Source == lang.SourceTraceAnalytics
}

// Result is a graded trace monitor.
type Result struct {
	Asset ir.Asset
	// Search is the TraceQL span search, and Metrics the TraceQL metrics
	// query to alert on; either is empty when it has no translation.
	Search  string
	Metrics string
}

// TranslateMonitor grades a trace-analytics monitor. It is always manual
// (Tempo has no ruler); the note carries the TraceQL when there is one.
func TranslateMonitor(a ir.Asset) (Result, error) {
	out := a
	out.Notes = append([]ir.Note(nil), a.Notes...)
	res := Result{}
	finish := func(notes ...ir.Note) (Result, error) {
		out.Notes = append(out.Notes, notes...)
		g, err := grade.Worst(ir.GradeManual, gradeOr(a.Grade))
		if err != nil {
			return Result{}, err
		}
		out.Grade = g
		if err := out.ValidateGraded(); err != nil {
			return Result{}, fmt.Errorf("tempo: %w", err)
		}
		res.Asset = out
		return res, nil
	}
	if a.Grade == ir.GradeManual {
		return finish() // the reader already explained why
	}
	if len(a.Queries) != 1 {
		return finish(ir.Note{Code: prometheus.NoteUnexpectedQueryCount,
			Message: fmt.Sprintf("A monitor should have exactly one query; this one has %d.", len(a.Queries))})
	}
	m, err := lang.ParseDatadogEventMonitor(a.Queries[0].Text)
	if err != nil {
		return finish(ir.Note{Code: NoteQueryParseFailed, Message: fmt.Sprintf("The trace-analytics monitor query could not be parsed: %v", err)})
	}
	if m.Source != lang.SourceTraceAnalytics {
		return finish(ir.Note{Code: NoteNotATraceMonitor, Message: fmt.Sprintf("The query reads %s, not spans.", m.Source)})
	}
	s := TranslateSearch(m.Query)
	if len(s.Blockers) > 0 {
		return finish(s.Blockers...)
	}
	res.Search = s.Query
	metrics, err := MetricsQuery(m, s.Query)
	if err != nil {
		return finish(append(s.Notes,
			ir.Note{Code: NoteNoRuler, Message: fmt.Sprintf("Tempo has no alerting ruler, so no rule was written. The span search in TraceQL is %s.", s.Query)},
			ir.Note{Code: NoteRollupUnsupported, Message: fmt.Sprintf("Build the aggregate by hand: %v.", err)})...)
	}
	res.Metrics = metrics
	notes := s.Notes
	cond := ""
	if m.Comparator != "" {
		th := m.Threshold
		if m.Measure == "@duration" {
			if v, err := strconv.ParseFloat(m.Threshold, 64); err == nil {
				th = strconv.FormatFloat(v/1e9, 'f', -1, 64)
				notes = append(notes, ir.Note{Code: NoteDurationSeconds, Message: fmt.Sprintf(
					"TraceQL metrics return durations in seconds; the Datadog threshold %s is in nanoseconds, %s s.", m.Threshold, th)})
			}
		}
		cond = fmt.Sprintf(" Alert when it is %s %s over %s.", m.Comparator, th, m.Window)
	}
	return finish(append(notes, ir.Note{Code: NoteNoRuler, Message: fmt.Sprintf(
		"Tempo has no alerting ruler, so no rule was written. Build the alert in Grafana on the TraceQL metrics query %s, with a step of %s.%s Or alert on span metrics in Prometheus.",
		metrics, m.Window, cond)})...)
}

func gradeOr(g ir.Grade) ir.Grade {
	if g == "" {
		return ir.GradeManual
	}
	return g
}
