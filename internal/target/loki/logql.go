// Package loki translates Datadog log monitors into LogQL and writes them as
// one Loki ruler rule group.
//
// Ported from the archived opsmastery/omk (internal/translate/logs.go), with
// one change: opsmk's dual-write sends logs to Loki over OTLP, and Loki keeps
// OTLP log attributes as structured metadata (dots become underscores). So
// attributes are filtered as fields directly, never through | json, which
// fails on lines that are not JSON and makes Loki reject the metric query.
//
// Like the PromQL writer, it does no I/O and reads no clock. LogQL has no Go
// parser here (that would pull in Loki itself), so the output is checked by
// the conformance cases and, by hand, against Loki's format_query endpoint.
package loki

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/lang"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

// Note codes the LogQL writer adds.
const (
	NoteLabelsAssumed      = "LOG_LABELS_ASSUMED"
	NoteSelectorAdded      = "LOG_STREAM_SELECTOR_ADDED"
	NoteAttributeField     = "LOG_ATTRIBUTE_FIELD"
	NoteTagAssumedField    = "LOG_TAG_ASSUMED_FIELD"
	NoteFreeText           = "LOG_FREE_TEXT_LINE_FILTER"
	NoteMeasureUnwrapped   = "LOG_MEASURE_UNWRAPPED"
	NoteUniqueCount        = "LOG_UNIQUE_COUNT"
	NotePerStreamCombined  = "LOG_PER_STREAM_COMBINED"
	NoteIndexIgnored       = "LOG_INDEX_IGNORED"
	NoteSearchUnsupported  = "LOG_SEARCH_UNSUPPORTED"
	NoteRollupUnsupported  = "LOG_ROLLUP_UNSUPPORTED"
	NoteNotALogMonitor     = "NOT_A_LOG_MONITOR"
	NoteQueryParseFailed   = "LOG_QUERY_PARSE_ERROR"
	NoteNoLinesNoSeries    = "LOG_NO_LINES_NO_SERIES"
	defaultSelectorLabel   = "service_name"
	structuredMetadataNote = "OTLP log attributes are structured metadata in Loki, with dots turned into underscores"
)

// streamLabels are Datadog reserved attributes that are Loki stream labels
// when logs arrive over OTLP: Loki indexes service.name and
// deployment.environment by default.
var streamLabels = map[string]string{
	"service": "service_name",
	"env":     "deployment_environment",
}

// metadataFields are reserved attributes that Loki keeps as structured
// metadata, not stream labels: host.name, and the level Loki detects.
var metadataFields = map[string]string{
	"host":   "host_name",
	"status": "detected_level",
}

// errUnsupported stops a translation; the blocker note says why.
var errUnsupported = fmt.Errorf("loki: unsupported")

// Options change how a search is translated.
type Options struct {
	// Variables writes a whole-value dashboard template variable, such as
	// service:$service, as a Grafana regex-formatted variable in a backtick
	// string. Without it a $ value is a literal, as it is in a monitor.
	Variables bool
	// Filler is the dashboard tool that fills the variable in. It decides
	// the form: Grafana's ${name:regex}, or ${name} for Perses.
	Filler Filler
}

// Filler is a dashboard tool that fills template variables in.
type Filler int

const (
	// FillGrafana writes ${name:regex}: Grafana escapes the selected
	// values and leaves the variable's all value as it is.
	FillGrafana Filler = iota
	// FillPerses writes ${name}. Perses applies a format to the all value
	// too, so ${name:regex} would turn .* into (\.\*) and All would match
	// nothing. With no format Perses writes one text as it is and several
	// values as (a|b), and escapes neither.
	FillPerses
)

// builder accumulates one LogQL query and its notes.
type builder struct {
	opts     Options
	stream   []matcher // stream selector
	lines    []string  // line filters
	filters  []string  // label filter stages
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

// Search is the result of translating a log search.
type Search struct {
	// Query is the LogQL log query (selector, line filters, label filters).
	Query string
	// Notes say what is approximate. Blockers are set, and Query empty,
	// when the search has no safe translation.
	Notes    []ir.Note
	Blockers []ir.Note
}

// TranslateSearch translates a parsed Datadog log search to a LogQL log
// query.
func TranslateSearch(e lang.SearchExpr) Search {
	return TranslateSearchWith(e, Options{})
}

// TranslateSearchWith is TranslateSearch with options.
func TranslateSearchWith(e lang.SearchExpr, o Options) Search {
	b := &builder{opts: o}
	if err := b.add(e, false); err != nil {
		return Search{Blockers: b.blockers}
	}
	return Search{Query: b.render(), Notes: b.notes}
}

func (b *builder) render() string {
	if !hasPositive(b.stream) {
		b.stream = append([]matcher{{label: defaultSelectorLabel, match: match{op: "=~", lit: quote(".+"), positive: true}}}, b.stream...)
		b.note(NoteSelectorAdded, "LogQL needs one positive stream matcher; %s=~\".+\" was added, which skips logs without that label.", defaultSelectorLabel)
	}
	var s strings.Builder
	ms := make([]string, len(b.stream))
	for i, m := range b.stream {
		ms[i] = m.label + m.op + m.lit
	}
	s.WriteString("{" + strings.Join(ms, ", ") + "}")
	for _, l := range b.lines {
		s.WriteString(" " + l)
	}
	for _, f := range b.filters {
		s.WriteString(" | " + f)
	}
	return s.String()
}

// matcher is one stream selector matcher, such as service_name="web".
type matcher struct {
	label string
	match
}

// match is the operator and the value, as a LogQL string literal, of a
// key:value term.
type match struct {
	op, lit string
	// positive marks a match that selects streams on its own: = with a
	// non-empty value, or =~ on a fixed pattern. A template variable never
	// does, since All (.*) matches an empty value.
	positive bool
}

func hasPositive(ms []matcher) bool {
	for _, m := range ms {
		if m.positive {
			return true
		}
	}
	return false
}

func (b *builder) add(e lang.SearchExpr, neg bool) error {
	switch n := e.(type) {
	case nil:
		return nil
	case lang.SearchAnd:
		if neg {
			return b.unsupported(NoteSearchUnsupported, "NOT over a group of search terms has no LogQL equivalent.")
		}
		for _, p := range n.Parts {
			if err := b.add(p, false); err != nil {
				return err
			}
		}
		return nil
	case lang.SearchNot:
		return b.add(n.X, !neg)
	case lang.SearchOr:
		return b.or(n, neg)
	case lang.SearchTerm:
		return b.term(n, neg)
	}
	return b.unsupported(NoteSearchUnsupported, "Unsupported search construct %T.", e)
}

// or handles OR between free-text terms, or between values of one key:
// each is one regex. OR across different keys has no single LogQL pipeline.
func (b *builder) or(n lang.SearchOr, neg bool) error {
	terms := make([]lang.SearchTerm, 0, len(n.Parts))
	for _, p := range n.Parts {
		t, ok := p.(lang.SearchTerm)
		if !ok || t.Op != ":" || (len(terms) > 0 && t.Key != terms[0].Key) {
			return b.unsupported(NoteSearchUnsupported, "OR between different search terms has no single LogQL pipeline; split the monitor into one per term.")
		}
		terms = append(terms, t)
	}
	if terms[0].Key == "" {
		return b.text(terms, neg)
	}
	var vals []string
	for _, t := range terms {
		vals = append(vals, t.Values...)
	}
	return b.term(lang.SearchTerm{Key: terms[0].Key, Op: ":", Values: vals}, neg)
}

func (b *builder) term(t lang.SearchTerm, neg bool) error {
	if t.Key == "" {
		return b.text([]lang.SearchTerm{t}, neg)
	}
	if strings.HasPrefix(t.Key, "@") {
		attr := strings.TrimPrefix(t.Key, "@")
		field := prometheus.LabelName(attr)
		b.note(NoteAttributeField, "Attribute @%s is read as the field %s: %s. Logs sent another way need a parser stage such as | json first.", attr, field, structuredMetadataNote)
		return b.labelFilter(field, t, neg, false)
	}
	if label, ok := streamLabels[t.Key]; ok && t.Op == ":" {
		b.note(NoteLabelsAssumed, "Datadog %s became the Loki label %s, the name Loki gives the OTLP resource attribute by default; check it against your Loki.", t.Key, label)
		m, err := b.match(t, neg, false)
		if err != nil {
			return err
		}
		b.stream = append(b.stream, matcher{label: label, match: m})
		return nil
	}
	if field, ok := metadataFields[t.Key]; ok {
		// Loki's detected_level is lower case, so status values are lowered.
		// A template variable is filled in later: its name is kept as it is
		// and its match ignores case.
		status := t.Key == "status"
		if status {
			t.Values = b.lowerValues(t.Values)
		}
		b.note(NoteLabelsAssumed, "Datadog %s became the Loki field %s, which Loki keeps as structured metadata for OTLP logs; check it against your Loki.", t.Key, field)
		return b.labelFilter(field, t, neg, status)
	}
	field := prometheus.LabelName(t.Key)
	b.note(NoteTagAssumedField, "Tag %s is assumed to be a stream label or structured metadata field named %s.", t.Key, field)
	return b.labelFilter(field, t, neg, false)
}

// lowerValues lowers fixed values. A template variable keeps its name:
// Grafana and Perses look it up with its letter case.
func (b *builder) lowerValues(vs []string) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = v
		if !b.isVariable(v) {
			out[i] = strings.ToLower(v)
		}
	}
	return out
}

func (b *builder) isVariable(v string) bool { return b.opts.Variables && lang.IsTemplateVariable(v) }

// match writes the operator and value of a key:value term: the literal for
// one plain value, or an alternation regex with * wildcards as .* (LogQL
// regex matchers are anchored).
//
// A template variable becomes Grafana's ${name:regex} in a backtick string.
// Grafana's regex format puts one backslash before each regex character of
// a selected value, and Loki takes \. in a backtick string and refuses it
// in a double-quoted one. fold makes that match ignore case. For Perses the
// variable is ${name}, see FillPerses.
func (b *builder) match(t lang.SearchTerm, neg, fold bool) (match, error) {
	vals := t.Values
	hasVar, regex := false, len(vals) > 1
	for _, v := range vals {
		hasVar = hasVar || b.isVariable(v)
		regex = regex || lang.HasWildcard(v)
	}
	regex = regex || hasVar
	var m match
	switch {
	case regex && neg:
		m.op = "!~"
	case regex:
		m.op = "=~"
	case neg:
		m.op = "!="
	default:
		m.op = "="
	}
	if !regex {
		m.lit, m.positive = quote(vals[0]), !neg && vals[0] != ""
		return m, nil
	}
	parts := make([]string, len(vals))
	for i, v := range vals {
		if b.isVariable(v) {
			parts[i] = "${" + v[1:] + ":regex}"
			if b.opts.Filler == FillPerses {
				parts[i] = "${" + v[1:] + "}"
			}
			continue
		}
		parts[i] = wildcardRegex(v)
	}
	pattern := strings.Join(parts, "|")
	if !hasVar {
		m.lit, m.positive = quote(pattern), !neg
		return m, nil
	}
	if fold {
		pattern = "(?i)" + pattern
	}
	if strings.Contains(pattern, "`") {
		return m, b.unsupported(NoteSearchUnsupported, "A value of %s holds a backtick next to a template variable; the variable needs a backtick string, which cannot hold one.", t.Key)
	}
	m.lit = "`" + pattern + "`"
	for _, v := range vals {
		if !b.isVariable(v) {
			continue
		}
		msg := fmt.Sprintf("Search %s:%s uses a dashboard template variable; it was written as a regex match on ${%s:regex} in a backtick string, which Grafana fills in with the selected values, regex-escaped, or with .* for All.", t.Key, v, v[1:])
		if b.opts.Filler == FillPerses {
			msg = fmt.Sprintf("Search %s:%s uses a dashboard template variable; it was written as a regex match on ${%s} in a backtick string, which Perses fills in with the selected values as (a|b), or with .* for All. Perses does not escape the values: a selected value is read as a regex, so a dot in it matches any character, and a value with + * ? ( ) [ ] { } | or a backslash matches something else or breaks the query.", t.Key, v, v[1:])
		}
		if neg {
			msg += fmt.Sprintf(" The match is negated: with All selected it matches nothing, where Datadog's -%s:* matches logs without %s.", t.Key, t.Key)
		} else {
			msg += fmt.Sprintf(" With All selected it also matches logs without %s, where Datadog's %s:* matches only logs that have it.", t.Key, t.Key)
		}
		msg += " A selected value that holds a backtick breaks the query. The variable lists its values from Prometheus."
		if fold {
			msg += " The match ignores case, since Loki's level is lower case and the variable's values need not be."
		}
		b.note(prometheus.NoteTemplateVariable, "%s", msg)
	}
	return m, nil
}

func wildcardRegex(v string) string {
	parts := strings.Split(v, "*")
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	return strings.Join(parts, ".*")
}

var invert = map[string]string{">": "<=", ">=": "<", "<": ">=", "<=": ">"}

func (b *builder) labelFilter(field string, t lang.SearchTerm, neg, fold bool) error {
	switch t.Op {
	case ":":
		m, err := b.match(t, neg, fold)
		if err != nil {
			return err
		}
		b.filters = append(b.filters, field+m.op+m.lit)
	case ">", ">=", "<", "<=":
		v, err := b.number(t.Values[0])
		if err != nil {
			return err
		}
		op := t.Op
		if neg {
			op = invert[op]
		}
		b.filters = append(b.filters, field+" "+op+" "+v)
	case "range":
		lo, err := b.number(t.Values[0])
		if err != nil {
			return err
		}
		hi, err := b.number(t.Values[1])
		if err != nil {
			return err
		}
		if neg {
			b.filters = append(b.filters, field+" < "+lo+" or "+field+" > "+hi)
		} else {
			b.filters = append(b.filters, field+" >= "+lo, field+" <= "+hi)
		}
	default:
		return b.unsupported(NoteSearchUnsupported, "Unsupported comparison %s.", t.Op)
	}
	return nil
}

var durationValue = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?(ns|us|µs|ms|s|m|h)$`)

// number checks a comparison value: a number or a duration, both of which
// LogQL label filters compare as numbers.
func (b *builder) number(v string) (string, error) {
	if _, err := strconv.ParseFloat(v, 64); err == nil {
		return v, nil
	}
	if durationValue.MatchString(v) {
		return v, nil
	}
	return "", b.unsupported(NoteSearchUnsupported, "The comparison with %q needs a number or a duration.", v)
}

// text turns free-text terms, alternatives of each other, into one
// case-insensitive line filter. A phrase is literal; a word may hold *.
func (b *builder) text(ts []lang.SearchTerm, neg bool) error {
	var parts []string
	for _, t := range ts {
		for _, v := range t.Values {
			if v == "*" && !t.Quoted {
				if neg {
					return b.unsupported(NoteSearchUnsupported, "A negated * matches no line.")
				}
				return nil // any line matches: no filter
			}
			if t.Quoted || !lang.HasWildcard(v) {
				parts = append(parts, regexp.QuoteMeta(v))
			} else {
				parts = append(parts, wildcardRegex(v))
			}
		}
	}
	re := "(?i)" + parts[0]
	if len(parts) > 1 {
		re = "(?i)(" + strings.Join(parts, "|") + ")"
	}
	op := "|~"
	if neg {
		op = "!~"
	}
	b.lines = append(b.lines, op+" "+quote(re))
	b.note(NoteFreeText, "Free-text search became a case-insensitive line filter: Datadog matches words in the message, LogQL matches anywhere in the line.")
	return nil
}

// quote writes a LogQL string literal.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

var pcRollup = regexp.MustCompile(`^pc([1-9][0-9]?(\.[0-9]+)?)$`)

// Metric is the result of translating a log monitor's aggregate.
type Metric struct {
	// Query is the LogQL metric query, without the threshold.
	Query    string
	Notes    []ir.Note
	Blockers []ir.Note
}

// TranslateMonitor translates the aggregate of a parsed log monitor (search,
// rollup, group-by, window) to a LogQL metric query.
func TranslateMonitor(m *lang.EventMonitor) Metric {
	return TranslateMonitorWith(m, Options{})
}

// TranslateMonitorWith is TranslateMonitor with options.
func TranslateMonitorWith(m *lang.EventMonitor, o Options) Metric {
	b := &builder{opts: o}
	q, err := b.metric(m)
	if err != nil {
		return Metric{Blockers: b.blockers}
	}
	return Metric{Query: q, Notes: b.notes}
}

func (b *builder) metric(m *lang.EventMonitor) (string, error) {
	if m.Source != lang.SourceLogs {
		return "", b.unsupported(NoteNotALogMonitor, "The query reads %s, not logs.", m.Source)
	}
	if err := b.add(m.Query, false); err != nil {
		return "", err
	}
	if len(m.Indexes) > 1 || (len(m.Indexes) == 1 && m.Indexes[0] != "*") {
		b.note(NoteIndexIgnored, "Datadog log indexes (%s) have no Loki equivalent and were ignored.", strings.Join(m.Indexes, ", "))
	}
	var by []string
	for _, g := range m.By {
		attr := strings.TrimPrefix(g, "@")
		switch {
		case strings.HasPrefix(g, "@"):
			by = append(by, prometheus.LabelName(attr))
			b.note(NoteAttributeField, "Attribute @%s is read as the field %s: %s. Logs sent another way need a parser stage such as | json first.", attr, prometheus.LabelName(attr), structuredMetadataNote)
		case streamLabels[attr] != "":
			by = append(by, streamLabels[attr])
			b.note(NoteLabelsAssumed, "Datadog %s became the Loki label %s, the name Loki gives the OTLP resource attribute by default; check it against your Loki.", attr, streamLabels[attr])
		case metadataFields[attr] != "":
			by = append(by, metadataFields[attr])
			b.note(NoteLabelsAssumed, "Datadog %s became the Loki field %s, which Loki keeps as structured metadata for OTLP logs; check it against your Loki.", attr, metadataFields[attr])
		default:
			by = append(by, prometheus.LabelName(attr))
			b.note(NoteTagAssumedField, "Tag %s is assumed to be a stream label or structured metadata field named %s.", attr, prometheus.LabelName(attr))
		}
	}
	window := "[" + m.Window + "]"

	switch m.Rollup {
	case "count":
		return aggregate("sum", by, "count_over_time("+b.render()+" "+window+")"), nil
	case "cardinality":
		if m.Measure == "" {
			return "", b.unsupported(NoteRollupUnsupported, "The cardinality rollup has no attribute.")
		}
		field := prometheus.LabelName(strings.TrimPrefix(m.Measure, "@"))
		b.filters = append(b.filters, field+`!=""`)
		b.note(NoteUniqueCount, "The unique count of %s became a count of distinct %s values; Datadog's unique count is an estimate, and an attribute with many values can reach Loki's series limit.", m.Measure, field)
		inner := aggregate("sum", append(append([]string(nil), by...), field), "count_over_time("+b.render()+" "+window+")")
		return aggregate("count", by, inner), nil
	}
	if m.Measure == "" {
		return "", b.unsupported(NoteRollupUnsupported, "The %s rollup has no measure attribute.", m.Rollup)
	}
	field := prometheus.LabelName(strings.TrimPrefix(m.Measure, "@"))
	var fn string
	switch m.Rollup {
	case "avg", "sum", "min", "max":
		fn = m.Rollup + "_over_time("
	case "median":
		fn = "quantile_over_time(0.5, "
	default:
		pc := pcRollup.FindStringSubmatch(m.Rollup)
		if pc == nil {
			return "", b.unsupported(NoteRollupUnsupported, "The log rollup %s has no LogQL equivalent.", m.Rollup)
		}
		n, _ := strconv.ParseFloat(pc[1], 64)
		fn = "quantile_over_time(" + strconv.FormatFloat(n/100, 'f', -1, 64) + ", "
	}
	b.note(NoteMeasureUnwrapped, "The measure %s is unwrapped from the field %s, and lines where it is not a number are dropped; check that its unit matches Datadog's.", m.Measure, field)
	inner := fn + b.render() + " | unwrap " + field + ` | __error__="" ` + window + ")"
	outer := map[string]string{"sum": "sum", "min": "min", "max": "max"}[m.Rollup]
	if outer == "" {
		outer = "max"
		if m.Rollup == "avg" {
			outer = "avg"
		}
		b.note(NotePerStreamCombined, "LogQL computes %s per log stream, and the streams are combined with %s(); Datadog computes one %s over all matching logs.", m.Rollup, outer, m.Rollup)
	}
	return aggregate(outer, by, inner), nil
}

func aggregate(agg string, by []string, inner string) string {
	if len(by) == 0 {
		return agg + "(" + inner + ")"
	}
	return agg + " by (" + strings.Join(by, ", ") + ") (" + inner + ")"
}
