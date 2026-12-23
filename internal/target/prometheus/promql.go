// Package prometheus writes Prometheus alerting rules (PromQL) from ir assets.
//
// See docs/design/promql-writer.md for the mapping, grading and output shape.
package prometheus

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"

	"github.com/opsmastery/migration-kit/internal/ir"
)

// promParser parses PromQL with the default function set. Prometheus 3.x
// (v0.316) replaced the package-level parser.ParseExpr with a Parser built
// from options; it holds no state between calls.
var promParser = parser.NewParser(parser.Options{})

// Note codes written by the PromQL writer.
const (
	NoteMetricNameUnmapped     = "METRIC_NAME_UNMAPPED"
	NoteLabelNameSanitised     = "LABEL_NAME_SANITISED"
	NoteDefaultSpaceAggAvg     = "DEFAULT_SPACE_AGG_AVG"
	NoteMetricTypeAssumedGauge = "METRIC_TYPE_ASSUMED_GAUGE"
	NoteCounterAssumed         = "COUNTER_ASSUMED"
	NoteRollupAlignment        = "ROLLUP_ALIGNMENT"
	NoteFillDropped            = "FILL_DROPPED"
	NoteDiffAsDelta            = "DIFF_AS_DELTA"
	NoteTimeAggSubquery        = "TIME_AGG_SUBQUERY"
	NoteVectorMatchUnclear     = "VECTOR_MATCH_UNCLEAR"
	NoteUnsupportedFunction    = "UNSUPPORTED_FUNCTION"
	NoteUnsupportedCombination = "UNSUPPORTED_COMBINATION"
	NoteNotAMetricQuery        = "NOT_A_METRIC_QUERY"
	NoteNoThreshold            = "NO_THRESHOLD"
	NoteThresholdMismatch      = "THRESHOLD_MISMATCH"
	NoteNoDataNotTranslated    = "NO_DATA_ALERT_NOT_TRANSLATED"
	NoteUnexpectedQueryCount   = "UNEXPECTED_QUERY_COUNT"
	NoteUnverified             = "TRANSLATION_UNVERIFIED"
	NoteTemplateVarsLiteral    = "TEMPLATE_VARIABLES_LITERAL"
	NoteTemplateVariable       = "TEMPLATE_VARIABLE"
	NoteMetricMapped           = "METRIC_MAPPED"
	NoteTagNameUnmapped        = "TAG_NAME_UNMAPPED"
	NoteResourceAttributeLabel = "RESOURCE_ATTRIBUTE_LABEL"
	NoteCounterOnGauge         = "COUNTER_FUNCTION_ON_GAUGE"
	NoteDerivOnGauge           = "DERIV_ON_GAUGE"
	NoteTagWildcard            = "TAG_WILDCARD"
	NoteTagExcluded            = "TAG_EXCLUDED"
	NoteForecastWindow         = "FORECAST_WINDOW"
	NoteKeywordArgument        = "KEYWORD_ARGUMENT"
	NoteCounterRangeWidened    = "COUNTER_RANGE_WIDENED"
	NoteHistogramQuantile      = "HISTOGRAM_QUANTILE"
	NoteHistogramAverage       = "HISTOGRAM_AVERAGE"
)

// templateVarRE matches a whole tag value that is a dashboard template
// variable, such as $env.
var templateVarRE = regexp.MustCompile(`^\$[A-Za-z_][A-Za-z0-9_]*$`)

// NameMapper maps a Datadog metric name to a Prometheus metric name.
// mapped is false when no mapping was found and the name was only sanitised.
type NameMapper interface {
	MapMetric(datadogName string) (promName string, mapped bool)
}

// MetricMapper is an optional extension of NameMapper: a mapper that knows
// how a metric reads on the target (a mapping pack entry) returns it here,
// and the writer applies its transforms. See
// docs/design/mapping-transforms.md.
type MetricMapper interface {
	MetricMapping(datadogName string) (ir.MetricMapping, bool)
}

// SanitisingMapper is the default NameMapper: it replaces characters that are
// not valid in a Prometheus metric name with '_' and reports mapped=false.
type SanitisingMapper struct{}

// MapMetric implements NameMapper.
func (SanitisingMapper) MapMetric(name string) (string, bool) {
	return sanitise(name, true), false
}

// Options configures the writer.
type Options struct {
	// Names maps metric names. Default: SanitisingMapper.
	Names NameMapper
	// Step is the subquery step and the default range for range functions.
	// Default: 1m.
	Step time.Duration
	// SampleInterval is how often the target receives each series (scrape
	// or OTLP export interval). Counter and difference reads cover at least
	// four samples: see docs/design/counter-range.md. Default: 1m.
	SampleInterval time.Duration
	// Events translates a dashboard panel whose queries read logs or spans
	// (and log list panels). Nil: such panels are manual. The Grafana
	// writer sets it; formats without Loki and Tempo panels do not.
	Events func(ir.Panel) PanelResult
}

func (o Options) withDefaults() Options {
	if o.Names == nil {
		o.Names = SanitisingMapper{}
	}
	if o.Step <= 0 {
		o.Step = time.Minute
	}
	if o.SampleInterval <= 0 {
		o.SampleInterval = time.Minute
	}
	return o
}

// samplesPerRead is how many samples a counter or difference read covers
// at least.
const samplesPerRead = 4

// Translate converts a parsed Datadog query into PromQL.
//
// A construct with no safe translation gives grade manual, an empty string and
// a note; err is only returned for a nil tree or a writer bug (output that
// fails the round-trip check). The best grade is approximate: exact needs
// conformance evidence over fixture data, which does not exist yet.
func Translate(expr *ir.Expr, opts Options) (promql string, notes []ir.Note, g ir.Grade, err error) {
	promql, notes, g, _, err = translateExpr(expr, opts)
	return promql, notes, g, err
}

// translateExpr is Translate that also returns the tags written under
// another label than plain sanitising gives (tag → label).
func translateExpr(expr *ir.Expr, opts Options) (string, []ir.Note, ir.Grade, map[string]string, error) {
	if expr == nil {
		return "", nil, "", nil, errors.New("prometheus: nil expression")
	}
	t := newTranslator(opts)
	n, err := t.translate(*expr, rangeMode{})
	if err != nil {
		if errors.Is(err, errUnsupported) {
			return "", t.blockers, ir.GradeManual, nil, nil
		}
		return "", nil, "", nil, err
	}
	promql, err := finish(n.expr)
	if err != nil {
		return "", nil, "", nil, err
	}
	return promql, t.notes, t.grade(), t.labels, nil
}

// LabelsAnnotation is the rule annotation holding the tags a rule writes
// under another label than plain sanitising gives, as tag=label pairs
// separated by commas, for alert parity.
const LabelsAnnotation = "opsmk_labels"

// FormatLabels renders a tag → label map for LabelsAnnotation.
func FormatLabels(m map[string]string) string {
	parts := make([]string, 0, len(m))
	for _, k := range sortedKeys(m) {
		parts = append(parts, k+"="+m[k])
	}
	return strings.Join(parts, ",")
}

// ParseLabels reads LabelsAnnotation back.
func ParseLabels(s string) map[string]string {
	out := map[string]string{}
	for _, p := range strings.Split(s, ",") {
		if k, v, ok := strings.Cut(strings.TrimSpace(p), "="); ok && k != "" && v != "" {
			out[k] = v
		}
	}
	return out
}

// errUnsupported stops translation when a construct has no safe mapping. The
// reason is already recorded as a note.
var errUnsupported = errors.New("unsupported")

type translator struct {
	opts  Options
	notes []ir.Note
	// labels records tags written under another label than plain
	// sanitising gives (tag → label), for parity tooling.
	labels map[string]string
	// blockers are the notes that made the translation manual. A manual
	// result reports only these, not the assumptions collected before.
	blockers []ir.Note
}

func newTranslator(opts Options) *translator {
	return &translator{opts: opts.withDefaults()}
}

func (t *translator) note(code, format string, args ...any) {
	n := ir.Note{Code: code, Message: fmt.Sprintf(format, args...)}
	for _, have := range t.notes {
		if have == n {
			return
		}
	}
	t.notes = append(t.notes, n)
}

// unsupported records a blocking note and returns errUnsupported.
func (t *translator) unsupported(code, format string, args ...any) error {
	t.blockers = append(t.blockers, ir.Note{Code: code, Message: fmt.Sprintf(format, args...)})
	return errUnsupported
}

// grade is approximate for any finished translation: every leaf records an
// assumption, and exact is not allowed without conformance evidence.
func (t *translator) grade() ir.Grade {
	if len(t.notes) == 0 {
		t.note(NoteUnverified, "Translation has not been checked against fixture data.")
	}
	return ir.GradeApproximate
}

// node is a translated subtree.
type node struct {
	expr   parser.Expr
	scalar bool
	groups []string // group-by labels of a vector result, sorted
}

// rangeMode carries range functions written after a space aggregator down to
// the metric selector, where PromQL needs them.
type rangeMode struct {
	counter     string // "", "rate", "count" or "delta"
	counterFrom string // Datadog name that set counter, for notes
	rollup      string // "", or avg/sum/min/max/count
	rollupRange time.Duration
	offset      time.Duration
	hist        string // "bucket", "sum" or "count": which series of a histogram to read
}

func (m rangeMode) pending() bool { return m.counter != "" || m.rollup != "" }

func (m rangeMode) describe() string {
	var parts []string
	if m.counter != "" {
		parts = append(parts, m.counterFrom)
	}
	if m.rollup != "" {
		parts = append(parts, "rollup("+m.rollup+")")
	}
	return strings.Join(parts, " and ")
}

var spaceAggs = map[string]parser.ItemType{"avg": parser.AVG, "sum": parser.SUM, "min": parser.MIN, "max": parser.MAX}

var timeAggFuncs = map[string]string{
	"avg": "avg_over_time", "sum": "sum_over_time", "min": "min_over_time",
	"max": "max_over_time", "last": "last_over_time",
}

var rollupFuncs = map[string]string{
	"avg": "avg_over_time", "sum": "sum_over_time", "min": "min_over_time",
	"max": "max_over_time", "count": "count_over_time",
}

var binaryOps = map[string]parser.ItemType{
	"+": parser.ADD, "-": parser.SUB, "*": parser.MUL, "/": parser.DIV,
	">": parser.GTR, ">=": parser.GTE, "<": parser.LSS, "<=": parser.LTE,
	"==": parser.EQLC, "!=": parser.NEQ,
}

var offsetFuncs = map[string]time.Duration{
	"hour_before": time.Hour, "day_before": 24 * time.Hour, "week_before": 7 * 24 * time.Hour,
}

func (t *translator) translate(e ir.Expr, m rangeMode) (node, error) {
	switch e.Kind {
	case ir.ExprNumber:
		if m.pending() {
			return node{}, t.unsupported(NoteUnsupportedCombination, "%s cannot be applied to the number %s.", m.describe(), e.Value)
		}
		v, err := strconv.ParseFloat(e.Value, 64)
		if err != nil {
			return node{}, fmt.Errorf("prometheus: bad number %q: %w", e.Value, err)
		}
		return node{expr: &parser.NumberLiteral{Val: v}, scalar: true}, nil
	case ir.ExprMetric:
		if mm, ok := t.mapping(e.Name); ok && mm.Histogram {
			t.note(NoteDefaultSpaceAggAvg, "Metric %q has no space aggregator; Datadog's default avg was used.", e.Name)
			return t.histogramAggregate(e, "avg", nil, mm, m)
		}
		leaf, err := t.leaf(e, m)
		if err != nil {
			return node{}, err
		}
		t.note(NoteDefaultSpaceAggAvg, "Metric %q has no space aggregator; Datadog's default avg was used.", e.Name)
		return node{expr: &parser.AggregateExpr{Op: parser.AVG, Expr: leaf}}, nil
	case ir.ExprAggregate:
		if w, ok := e.Labels["window"]; ok {
			return t.timeAggregate(e, w, m)
		}
		return t.spaceAggregate(e, m)
	case ir.ExprFunc:
		return t.function(e, m)
	case ir.ExprBinary:
		return t.binary(e, m)
	default:
		return node{}, t.unsupported(NoteUnsupportedCombination, "A %s node (%q) cannot be translated here.", e.Kind, e.Value)
	}
}

func (t *translator) spaceAggregate(e ir.Expr, m rangeMode) (node, error) {
	if len(e.Args) > 0 && e.Args[0].Kind == ir.ExprMetric {
		if mm, ok := t.mapping(e.Args[0].Name); ok && mm.Histogram {
			return t.histogramAggregate(e.Args[0], e.Name, e.Args[1:], mm, m)
		}
	}
	op, ok := spaceAggs[e.Name]
	if !ok {
		return node{}, t.unsupported(NoteUnsupportedFunction, "Aggregator %q has no PromQL translation yet.", e.Name)
	}
	if len(e.Args) == 0 || e.Args[0].Kind != ir.ExprMetric {
		return node{}, fmt.Errorf("prometheus: aggregate %q without a metric", e.Name)
	}
	mm, _ := t.mapping(e.Args[0].Name)
	var groups []string
	for _, g := range e.Args[1:] {
		ln := t.tagLabel(mm, e.Args[0].Name, g.Value)
		if _, folded := mmFold(mm)[ln]; folded {
			return node{}, t.unsupported(NoteUnsupportedCombination, "The query groups %q by %s, which the mapping (pack %s) collapses; the vendor metric has no such tag.", e.Args[0].Name, g.Value, mm.Pack)
		}
		groups = append(groups, ln)
	}
	leaf, err := t.leaf(e.Args[0], m)
	if err != nil {
		return node{}, err
	}
	sorted := append([]string(nil), groups...)
	sort.Strings(sorted)
	return node{expr: &parser.AggregateExpr{Op: op, Expr: leaf, Grouping: groups}, groups: sorted}, nil
}

func (t *translator) timeAggregate(e ir.Expr, window string, m rangeMode) (node, error) {
	fn, ok := timeAggFuncs[e.Name]
	if !ok {
		return node{}, t.unsupported(NoteUnsupportedFunction, "Time aggregator %q has no PromQL translation yet.", e.Name)
	}
	if m.pending() {
		return node{}, t.unsupported(NoteUnsupportedCombination, "%s cannot be applied around a time aggregation.", m.describe())
	}
	if strings.HasPrefix(window, "next_") {
		return node{}, t.unsupported(NoteForecastWindow, "%s(%s) looks into the future (a forecast monitor); PromQL has no forecast, predict_linear() is the nearest and needs a design by hand.", e.Name, window)
	}
	d, err := windowDuration(window)
	if err != nil {
		return node{}, err
	}
	if len(e.Args) != 1 {
		return node{}, fmt.Errorf("prometheus: time aggregate %q needs one argument", e.Name)
	}
	inner, err := t.translate(e.Args[0], m)
	if err != nil {
		return node{}, err
	}
	if inner.scalar {
		return node{}, t.unsupported(NoteUnsupportedCombination, "Time aggregation over a constant cannot be translated.")
	}
	t.note(NoteTimeAggSubquery, "%s over %s is evaluated as a subquery with a %s step, which resamples the series.", e.Name, window, durationString(t.opts.Step))
	sub := &parser.SubqueryExpr{Expr: &parser.ParenExpr{Expr: inner.expr}, Range: d, Step: t.opts.Step}
	return node{expr: call(fn, sub), groups: inner.groups}, nil
}

func (t *translator) function(e ir.Expr, m rangeMode) (node, error) {
	if len(e.Args) == 0 {
		return node{}, fmt.Errorf("prometheus: function %q without arguments", e.Name)
	}
	arg := e.Args[0]
	for _, a := range e.Args[1:] {
		if a.Kind == ir.ExprKeyword {
			return node{}, t.unsupported(NoteKeywordArgument, "%s() has the keyword argument %s=, which has no PromQL translation.", e.Name, a.Name)
		}
	}
	switch e.Name {
	case "as_rate", "per_second":
		return t.withCounter(e, m, "rate")
	case "as_count":
		return t.withCounter(e, m, "count")
	case "diff":
		return t.withCounter(e, m, "delta")
	case "rollup":
		if m.rollup != "" {
			return node{}, t.unsupported(NoteUnsupportedCombination, "Two rollups on the same query cannot be translated.")
		}
		agg, secs, err := t.rollupArgs(e)
		if err != nil {
			return node{}, err
		}
		m.rollup, m.rollupRange = agg, secs
		return t.translate(arg, m)
	case "fill":
		t.note(NoteFillDropped, "fill() was dropped; PromQL has no gap filling, so missing points stay missing.")
		return t.translate(arg, m)
	case "per_minute", "per_hour":
		if m.pending() {
			return node{}, t.unsupported(NoteUnsupportedCombination, "%s cannot be applied around %s.", m.describe(), e.Name)
		}
		factor := 60.0
		if e.Name == "per_hour" {
			factor = 3600
		}
		m.counter, m.counterFrom = "rate", e.Name
		inner, err := t.translate(arg, m)
		if err != nil {
			return node{}, err
		}
		return node{expr: binaryExpr(parser.MUL, inner.expr, &parser.NumberLiteral{Val: factor}, false), groups: inner.groups}, nil
	case "abs", "clamp_min", "clamp_max":
		return t.mathFunction(e, m)
	case "timeshift":
		if len(e.Args) != 2 || e.Args[1].Kind != ir.ExprNumber {
			return node{}, t.unsupported(NoteUnsupportedCombination, "timeshift() needs a query and a number of seconds.")
		}
		secs, err := strconv.ParseFloat(e.Args[1].Value, 64)
		if err != nil || secs >= 0 || secs != float64(int64(secs)) {
			return node{}, t.unsupported(NoteUnsupportedCombination, "timeshift(%s) cannot be translated; only whole negative seconds (a shift into the past) are supported.", e.Args[1].Value)
		}
		m.offset += time.Duration(-secs) * time.Second
		return t.translate(arg, m)
	}
	if d, ok := offsetFuncs[e.Name]; ok {
		m.offset += d
		return t.translate(arg, m)
	}
	return node{}, t.unsupported(NoteUnsupportedFunction, "Function %q has no PromQL translation yet.", e.Name)
}

func (t *translator) withCounter(e ir.Expr, m rangeMode, counter string) (node, error) {
	if m.counter != "" {
		return node{}, t.unsupported(NoteUnsupportedCombination, "%s and %s on the same query cannot be translated.", m.counterFrom, e.Name)
	}
	m.counter, m.counterFrom = counter, e.Name
	return t.translate(e.Args[0], m)
}

func (t *translator) rollupArgs(e ir.Expr) (string, time.Duration, error) {
	if len(e.Args) < 2 || len(e.Args) > 3 || e.Args[1].Kind != ir.ExprString {
		return "", 0, t.unsupported(NoteUnsupportedCombination, "rollup() needs an aggregator and optional seconds.")
	}
	agg := e.Args[1].Value
	if _, ok := rollupFuncs[agg]; !ok {
		return "", 0, t.unsupported(NoteUnsupportedFunction, "rollup(%s) has no PromQL translation yet.", agg)
	}
	if len(e.Args) == 2 {
		return agg, 0, nil
	}
	secs, err := strconv.ParseFloat(e.Args[2].Value, 64)
	if e.Args[2].Kind != ir.ExprNumber || err != nil || secs <= 0 || secs != float64(int64(secs)) {
		return "", 0, t.unsupported(NoteUnsupportedCombination, "rollup interval %q must be a whole number of seconds.", e.Args[2].Value)
	}
	return agg, time.Duration(secs) * time.Second, nil
}

func (t *translator) mathFunction(e ir.Expr, m rangeMode) (node, error) {
	if m.pending() {
		return node{}, t.unsupported(NoteUnsupportedCombination, "%s cannot be applied around %s().", m.describe(), e.Name)
	}
	wantArgs := 2
	if e.Name == "abs" {
		wantArgs = 1
	}
	if len(e.Args) != wantArgs {
		return node{}, t.unsupported(NoteUnsupportedCombination, "%s() needs %d argument(s).", e.Name, wantArgs)
	}
	inner, err := t.translate(e.Args[0], m)
	if err != nil {
		return node{}, err
	}
	if inner.scalar {
		return node{}, t.unsupported(NoteUnsupportedCombination, "%s() of a constant cannot be translated.", e.Name)
	}
	args := parser.Expressions{inner.expr}
	if wantArgs == 2 {
		if e.Args[1].Kind != ir.ExprNumber {
			return node{}, t.unsupported(NoteUnsupportedCombination, "%s() needs a number as its second argument.", e.Name)
		}
		limit, err := t.translate(e.Args[1], rangeMode{})
		if err != nil {
			return node{}, err
		}
		args = append(args, limit.expr)
	}
	return node{expr: &parser.Call{Func: parser.Functions[e.Name], Args: args}, groups: inner.groups}, nil
}

func (t *translator) binary(e ir.Expr, m rangeMode) (node, error) {
	op, ok := binaryOps[e.Name]
	if !ok || len(e.Args) != 2 {
		return node{}, fmt.Errorf("prometheus: unknown binary operator %q", e.Name)
	}
	if m.pending() {
		return node{}, t.unsupported(NoteUnsupportedCombination, "%s cannot be applied around the %q operator.", m.describe(), e.Name)
	}
	lhs, err := t.translate(e.Args[0], m)
	if err != nil {
		return node{}, err
	}
	rhs, err := t.translate(e.Args[1], m)
	if err != nil {
		return node{}, err
	}
	if op.IsComparisonOperator() && lhs.scalar {
		return node{}, t.unsupported(NoteUnsupportedCombination, "A comparison with a constant on the left cannot be translated.")
	}
	bothVectors := !lhs.scalar && !rhs.scalar
	if bothVectors && strings.Join(lhs.groups, ",") != strings.Join(rhs.groups, ",") {
		return node{}, t.unsupported(NoteVectorMatchUnclear, "The two sides of %q are grouped differently (%v and %v), so it is unclear how series should be matched.", e.Name, lhs.groups, rhs.groups)
	}
	groups := lhs.groups
	if lhs.scalar {
		groups = rhs.groups
	}
	return node{expr: binaryExpr(op, lhs.expr, rhs.expr, bothVectors), scalar: lhs.scalar && rhs.scalar, groups: groups}, nil
}

// mapping returns the metric's mapping when the name mapper knows one.
func (t *translator) mapping(name string) (*ir.MetricMapping, bool) {
	mm, ok := t.opts.Names.(MetricMapper)
	if !ok {
		return nil, false
	}
	m, ok := mm.MetricMapping(name)
	if !ok {
		return nil, false
	}
	if m.Scale <= 0 {
		m.Scale = 1
	}
	return &m, true
}

func mmFold(mm *ir.MetricMapping) map[string]string {
	if mm == nil {
		return nil
	}
	return mm.Fold
}

// leaf builds the selector for a metric and applies any pending range mode
// and, for a mapped metric, the mapping's transforms.
func (t *translator) leaf(metric ir.Expr, m rangeMode) (parser.Expr, error) {
	// mk builds a matcher. A value Prometheus refuses (a regex that does not
	// compile, for example a wildcard value that is not valid UTF-8) makes
	// the query manual instead of panicking; the stand-in matcher is never
	// used, as leaf returns the error before building the selector.
	var bad error
	mk := func(mt labels.MatchType, name, value string) *labels.Matcher {
		lm, err := labels.NewMatcher(mt, name, value)
		if err != nil {
			if bad == nil {
				bad = t.unsupported(NoteUnsupportedCombination, "Metric %q: the value %q for label %s cannot be written as a PromQL matcher (%v).", metric.Name, value, name, err)
			}
			return &labels.Matcher{Type: labels.MatchEqual, Name: name, Value: value}
		}
		return lm
	}
	mm, mapped := t.mapping(metric.Name)
	var name string
	switch {
	case mapped && mm.Histogram:
		if m.hist == "" {
			return nil, t.unsupported(NoteUnsupportedCombination, "Metric %q is a distribution that maps to a histogram; only avg, sum, count and percentile aggregators translate.", metric.Name)
		}
		name = mm.Name + "_" + m.hist
	case mapped:
		name = mm.Name
	default:
		var nameMapped bool
		name, nameMapped = t.opts.Names.MapMetric(metric.Name)
		if !nameMapped {
			t.note(NoteMetricNameUnmapped, "Datadog metric %q was written as %q without a mapping; metric and tag names are assumed to match the target.", metric.Name, name)
		}
	}
	matchers := []*labels.Matcher{mk(labels.MatchEqual, model.MetricNameLabel, name)}
	seen := map[string]string{}
	var done []string // transforms applied, in words, for the note
	if mapped {
		for _, k := range sortedKeys(mm.Where) {
			matchers = append(matchers, mk(labels.MatchEqual, k, mm.Where[k]))
			seen[k] = mm.Where[k]
			done = append(done, fmt.Sprintf("selects %s=%q", k, mm.Where[k]))
		}
	}
	keys := make([]string, 0, len(metric.Labels))
	for k := range metric.Labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		ln := t.tagLabel(mm, metric.Name, k)
		v := metric.Labels[k]
		if prev, dup := seen[ln]; dup {
			if mapped && mm.Where[ln] == prev && prev == v {
				continue // the query repeats the mapping's own selection
			}
			if mapped && mm.Where[ln] != "" {
				return nil, t.unsupported(NoteUnsupportedCombination, "The query filters %q on %s:%s, but the mapping (pack %s) selects %s=%q: no series can match both.", metric.Name, k, v, mm.Pack, ln, mm.Where[ln])
			}
			return nil, t.unsupported(NoteUnsupportedCombination, "Tags on %q collide after sanitising to label %q.", metric.Name, ln)
		}
		if _, folded := mmFold(mm)[ln]; folded {
			return nil, t.unsupported(NoteUnsupportedCombination, "The query filters %q on %s, which the mapping (pack %s) collapses; the vendor metric has no such tag.", metric.Name, k, mm.Pack)
		}
		seen[ln] = v
		if strings.Contains(v, "*") && !templateVarRE.MatchString(v) {
			re := wildcardRegex(v)
			t.note(NoteTagWildcard, "Tag filter %s:%s has a wildcard; it was written as the regex matcher %s=~%q, which PromQL anchors to the whole value.", k, v, ln, re)
			matchers = append(matchers, mk(labels.MatchRegexp, ln, re))
			continue
		}
		if templateVarRE.MatchString(v) {
			// A dashboard template variable: the dashboard tool substitutes
			// it, possibly with several values or the all value ".*".
			t.note(NoteTemplateVariable, "Tag %s:%s is a dashboard template variable; it was written as the regex matcher %s=~%q, which the dashboard tool fills in.", k, v, ln, v)
			matchers = append(matchers, mk(labels.MatchRegexp, ln, v))
			continue
		}
		matchers = append(matchers, mk(labels.MatchEqual, ln, v))
	}
	for _, k := range sortedExcludeKeys(metric.Exclude) {
		ln := t.tagLabel(mm, metric.Name, k)
		vals := metric.Exclude[k]
		if _, folded := mmFold(mm)[ln]; folded {
			return nil, t.unsupported(NoteUnsupportedCombination, "The query excludes %s values on %q, a label the mapping (pack %s) collapses; the vendor metric has no such tag.", k, metric.Name, mm.Pack)
		}
		if _, dup := seen[ln]; dup && (!mapped || mm.Where[ln] == "") {
			return nil, t.unsupported(NoteUnsupportedCombination, "Tag %s on %q is both filtered and excluded after renaming to label %q.", k, metric.Name, ln)
		}
		if mapped {
			if w, ok := mm.Where[ln]; ok {
				for _, v := range vals {
					if v == w {
						return nil, t.unsupported(NoteUnsupportedCombination, "The query excludes %s:%s on %q, but the mapping (pack %s) selects %s=%q: no series can match.", k, v, metric.Name, mm.Pack, ln, w)
					}
				}
			}
		}
		regex := len(vals) > 1
		parts := make([]string, len(vals))
		for i, v := range vals {
			if strings.Contains(v, "*") || templateVarRE.MatchString(v) {
				regex = true
				parts[i] = wildcardRegex(v)
			} else {
				parts[i] = regexp.QuoteMeta(v)
			}
		}
		if regex {
			re := strings.Join(parts, "|")
			matchers = append(matchers, mk(labels.MatchNotRegexp, ln, re))
			t.note(NoteTagExcluded, "Negated tag filters on %s were written as %s!~%q; like Datadog, it also keeps series without the label.", k, ln, re)
		} else {
			matchers = append(matchers, mk(labels.MatchNotEqual, ln, vals[0]))
			t.note(NoteTagExcluded, "Negated tag filter !%s:%s was written as %s!=%q; like Datadog, it also keeps series without the label.", k, vals[0], ln, vals[0])
		}
	}
	if bad != nil {
		return nil, bad
	}
	vs := &parser.VectorSelector{Name: name, LabelMatchers: matchers, OriginalOffset: m.offset}

	if mapped && !mm.Histogram {
		switch {
		case mm.Read != "" && m.counter == "":
			// The vendor value is a per-interval count or per-second rate of
			// what the target keeps as a cumulative counter.
			m.counter = map[string]string{"rate": "rate", "increase": "count"}[mm.Read]
			m.counterFrom = "the mapping"
			done = append(done, "reads the cumulative counter with "+mm.Read+"()")
		case mm.Read != "" && m.counter == "delta":
			return nil, t.unsupported(NoteUnsupportedCombination, "diff on %q cannot be translated: the target metric is a cumulative counter.", metric.Name)
		case mm.Gauge && m.counter != "" && (m.counterFrom == "as_rate" || m.counterFrom == "as_count"):
			// Datadog ignores as_rate() and as_count() on a gauge.
			t.note(NoteCounterOnGauge, "%s() on %q was dropped: the metric is a gauge, on which Datadog ignores it.", m.counterFrom, metric.Name)
			m.counter, m.counterFrom = "", ""
		}
	}

	r := t.opts.Step
	if m.rollupRange > 0 {
		r = m.rollupRange
	}
	rng := &parser.MatrixSelector{VectorSelector: vs, Range: r}
	// wide is the range for reads that need two samples or more (rate,
	// increase, delta, deriv): at least samplesPerRead sample intervals.
	base := r
	wide := max(base, samplesPerRead*t.opts.SampleInterval)
	wideRng := &parser.MatrixSelector{VectorSelector: vs, Range: wide}
	widened := func(read string) {
		if wide > base {
			t.note(NoteCounterRangeWidened, "%s on %q reads %s, not %s: samples arrive every %s and the read needs at least %d of them. A burst shorter than %s is spread across it, so it reaches a threshold later and lower than in Datadog.", read, metric.Name, durationString(wide), durationString(base), durationString(t.opts.SampleInterval), samplesPerRead, durationString(wide))
		}
	}
	var out parser.Expr
	switch {
	case m.counter == "" && m.rollup == "":
		if !mapped || !mm.Gauge {
			t.note(NoteMetricTypeAssumedGauge, "Metric %q is read as a gauge; check its type in the target.", metric.Name)
		}
		out = vs
	case m.counter == "":
		t.note(NoteRollupAlignment, "rollup(%s) on %q became %s over %s; Datadog aligns rollup buckets to clock time, PromQL does not.", m.rollup, metric.Name, rollupFuncs[m.rollup], durationString(r))
		out = call(rollupFuncs[m.rollup], rng)
	case mapped && mm.Gauge && m.counter == "rate" && m.rollup == "":
		// per_second() and friends on a known gauge: Datadog takes the
		// change between points over time, PromQL's rate() would assume a
		// counter. deriv() is the per-second slope.
		t.note(NoteDerivOnGauge, "%s on the gauge %q became deriv() over %s, the per-second slope by linear regression; Datadog uses the difference between consecutive points.", m.counterFrom, metric.Name, durationString(wide))
		widened("deriv()")
		out = call("deriv", wideRng)
	case m.counter == "rate" && (m.rollup == "" || m.rollup == "avg"),
		m.counter == "count" && (m.rollup == "" || m.rollup == "sum"):
		fn := map[string]string{"rate": "rate", "count": "increase"}[m.counter]
		if wide > base && m.counter == "count" {
			// The count per base interval, averaged over the wider range.
			fn = "rate"
		}
		if m.counterFrom != "the mapping" {
			t.note(NoteCounterAssumed, "%s on %q became %s over %s, which assumes the metric is a monotonic counter in the target.", m.counterFrom, metric.Name, fn, durationString(wide))
		}
		if m.rollup != "" {
			t.note(NoteRollupAlignment, "rollup(%s) on %q set the %s interval to %s; Datadog aligns rollup buckets to clock time, PromQL does not.", m.rollup, metric.Name, fn, durationString(base))
		}
		out = call(fn, wideRng)
		if wide > base && m.counter == "count" {
			widened("the count per " + durationString(base))
			out = binaryExpr(parser.MUL, out, &parser.NumberLiteral{Val: base.Seconds()}, false)
		} else {
			widened(fn + "()")
		}
	case m.counter == "delta" && m.rollup == "":
		t.note(NoteDiffAsDelta, "diff on %q became delta over %s; Datadog's diff is the change between consecutive points.", metric.Name, durationString(wide))
		out = call("delta", wideRng)
		if wide > base {
			widened("diff")
			out = binaryExpr(parser.DIV, out, &parser.NumberLiteral{Val: float64(wide) / float64(base)}, false)
		}
	default:
		return nil, t.unsupported(NoteUnsupportedCombination, "%s on %q cannot be translated together.", m.describe(), metric.Name)
	}
	if !mapped {
		return out, nil
	}
	if mm.Histogram {
		// The caller aggregates and scales the histogram series.
		t.note(NoteMetricMapped, "Datadog metric %q was written as the histogram %q (mapping pack %s); the query reads its %s series.", metric.Name, mm.Name, mm.Pack, "_"+m.hist)
		return out, nil
	}

	if len(mm.Fold) > 0 {
		var op string
		ls := sortedKeys(mm.Fold)
		for _, l := range ls {
			if op != "" && mm.Fold[l] != op {
				return nil, t.unsupported(NoteUnsupportedCombination, "The mapping for %q collapses labels with different operations.", metric.Name)
			}
			op = mm.Fold[l]
		}
		agg, ok := spaceAggs[op]
		if !ok {
			return nil, fmt.Errorf("prometheus: fold operation %q", op)
		}
		out = &parser.AggregateExpr{Op: agg, Expr: out, Grouping: ls, Without: true}
		done = append(done, fmt.Sprintf("%s over %s (labels the vendor metric does not have)", op, strings.Join(ls, ", ")))
	}
	if mm.Scale != 1 && m.rollup != "count" {
		var how string
		out, how = toVendorUnit(out, mm.Scale)
		done = append(done, how)
	}
	msg := fmt.Sprintf("Datadog metric %q was written as %q (mapping pack %s)", metric.Name, name, mm.Pack)
	if len(done) > 0 {
		msg += "; the query " + strings.Join(done, ", ")
	}
	t.note(NoteMetricMapped, "%s.", msg)
	return out, nil
}

// tagLabel is the target label for a query tag of metric: the mapping's
// rename when there is one, else the sanitised tag name (noted).
func (t *translator) tagLabel(mm *ir.MetricMapping, metric, tag string) string {
	if mm != nil {
		if l, ok := mm.Labels[tag]; ok {
			if l != sanitise(tag, false) {
				if t.labels == nil {
					t.labels = map[string]string{}
				}
				t.labels[tag] = l
			}
			if attr, ok := mm.ResourceLabels[l]; ok {
				t.note(NoteResourceAttributeLabel, "Label %s comes from the resource attribute %s; Prometheus stores it as a label only when otlp.promote_resource_attributes lists %s (otherwise it is on target_info).", l, attr, attr)
			}
			return l
		}
		ln := t.labelName(tag)
		t.note(NoteTagNameUnmapped, "Tag %q of %q has no attribute mapping in pack %s; it was written as label %q, assumed to exist on the target.", tag, metric, mm.Pack, ln)
		return ln
	}
	return t.labelName(tag)
}

func sortedExcludeKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// wildcardRegex turns a Datadog tag value with "*" wildcards into an RE2
// pattern (PromQL anchors it). A template variable is kept as is.
func wildcardRegex(v string) string {
	if templateVarRE.MatchString(v) {
		return v
	}
	parts := strings.Split(v, "*")
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	return strings.Join(parts, ".*")
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// labelName sanitises a Datadog tag key into a Prometheus label name.
func (t *translator) labelName(key string) string {
	ln := sanitise(key, false)
	if ln != key {
		t.note(NoteLabelNameSanitised, "Tag %q was written as label %q.", key, ln)
	}
	return ln
}

// sanitise replaces characters invalid in a Prometheus name with '_'. Metric
// names may also contain ':'.
func sanitise(s string, metric bool) string {
	var b strings.Builder
	for i, r := range s {
		ok := r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(i > 0 && r >= '0' && r <= '9') || (metric && r == ':')
		switch {
		case ok:
			b.WriteRune(r)
		case i == 0 && r >= '0' && r <= '9':
			b.WriteString("_")
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

// windowDuration converts last_5m and similar to a duration.
func windowDuration(w string) (time.Duration, error) {
	rest, ok := strings.CutPrefix(w, "last_")
	if !ok || len(rest) < 2 {
		return 0, fmt.Errorf("prometheus: bad window %q", w)
	}
	n, err := strconv.Atoi(rest[:len(rest)-1])
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("prometheus: bad window %q", w)
	}
	unit := map[byte]time.Duration{'s': time.Second, 'm': time.Minute, 'h': time.Hour, 'd': 24 * time.Hour, 'w': 7 * 24 * time.Hour}[rest[len(rest)-1]]
	if unit == 0 {
		return 0, fmt.Errorf("prometheus: bad window %q", w)
	}
	return time.Duration(n) * unit, nil
}

func durationString(d time.Duration) string {
	return model.Duration(d).String()
}

func call(fn string, args ...parser.Expr) *parser.Call {
	return &parser.Call{Func: parser.Functions[fn], Args: args}
}

// precedence of the binary operators the writer emits, per the PromQL spec.
func precedence(op parser.ItemType) int {
	switch op {
	case parser.MUL, parser.DIV:
		return 5
	case parser.ADD, parser.SUB:
		return 4
	default: // comparisons
		return 3
	}
}

// binaryExpr builds a binary node, adding brackets the upstream printer would
// otherwise leave out.
func binaryExpr(op parser.ItemType, lhs, rhs parser.Expr, bothVectors bool) *parser.BinaryExpr {
	if b, ok := lhs.(*parser.BinaryExpr); ok && precedence(b.Op) < precedence(op) {
		lhs = &parser.ParenExpr{Expr: lhs}
	}
	if b, ok := rhs.(*parser.BinaryExpr); ok && precedence(b.Op) <= precedence(op) {
		rhs = &parser.ParenExpr{Expr: rhs}
	}
	e := &parser.BinaryExpr{Op: op, LHS: lhs, RHS: rhs}
	if bothVectors {
		e.VectorMatching = &parser.VectorMatching{Card: parser.CardOneToOne}
	}
	return e
}

// finish prints expr and checks that the printed text parses back to the same
// structure. A mismatch is a writer bug.
func finish(expr parser.Expr) (string, error) {
	out := expr.String()
	back, err := promParser.ParseExpr(out)
	if err != nil {
		return "", fmt.Errorf("prometheus: writer produced invalid PromQL %q: %w", out, err)
	}
	if want, got := canonical(expr), canonical(back); want != got {
		return "", fmt.Errorf("prometheus: writer output %q parses to a different tree:\n built: %s\nparsed: %s", out, want, got)
	}
	return out, nil
}

// canonical renders a tree with every binary operation bracketed and
// ParenExpr ignored, so two trees compare equal only if their structure is.
func canonical(e parser.Expr) string {
	switch n := e.(type) {
	case *parser.ParenExpr:
		return canonical(n.Expr)
	case *parser.BinaryExpr:
		return "(" + canonical(n.LHS) + " " + n.Op.String() + " " + canonical(n.RHS) + ")"
	case *parser.UnaryExpr:
		if lit, ok := n.Expr.(*parser.NumberLiteral); ok && n.Op == parser.SUB {
			return (&parser.NumberLiteral{Val: -lit.Val}).String()
		}
		return "(" + n.Op.String() + canonical(n.Expr) + ")"
	case *parser.AggregateExpr:
		kw := " by ("
		if n.Without {
			kw = " without ("
		}
		return n.Op.String() + kw + strings.Join(n.Grouping, ",") + ") (" + canonical(n.Expr) + ")"
	case *parser.Call:
		args := make([]string, len(n.Args))
		for i, a := range n.Args {
			args[i] = canonical(a)
		}
		return n.Func.Name + "(" + strings.Join(args, ", ") + ")"
	case *parser.SubqueryExpr:
		return "[" + canonical(n.Expr) + "]" + durationString(n.Range) + ":" + durationString(n.Step)
	default:
		return e.String()
	}
}

// toVendorUnit converts a value in the target's unit back to the vendor's,
// so thresholds and panel units keep their meaning: vendor = target /
// scale. It returns the expression and the change in words.
func toVendorUnit(out parser.Expr, scale float64) (parser.Expr, string) {
	inv := 1 / scale
	if inv*scale == 1 && len(strconv.FormatFloat(inv, 'g', -1, 64)) <= len(strconv.FormatFloat(scale, 'g', -1, 64)) {
		return binaryExpr(parser.MUL, out, &parser.NumberLiteral{Val: inv}, false), fmt.Sprintf("multiplies by %s to keep Datadog's unit", strconv.FormatFloat(inv, 'g', -1, 64))
	}
	return binaryExpr(parser.DIV, out, &parser.NumberLiteral{Val: scale}, false), fmt.Sprintf("divides by %s to keep Datadog's unit", strconv.FormatFloat(scale, 'g', -1, 64))
}

// histogramAggregate translates a space aggregation of a Datadog
// distribution whose mapping is a Prometheus histogram
// (docs/design/distributions.md):
//
//	pNN   histogram_quantile(0.NN, sum by (g, le) (rate(m_bucket[r])))
//	avg   sum by (g) (rate(m_sum[r])) / sum by (g) (rate(m_count[r]))
//	sum   sum by (g) (increase(m_sum[r]))
//
// min and max are not kept by Prometheus histograms, so they are manual.
// The result is converted back to the vendor's unit.
func (t *translator) histogramAggregate(metric ir.Expr, op string, groupArgs []ir.Expr, mm *ir.MetricMapping, m rangeMode) (node, error) {
	if m.pending() {
		return node{}, t.unsupported(NoteUnsupportedCombination, "%s on the distribution %q cannot be translated: the target is a histogram.", m.describe(), metric.Name)
	}
	var groups []string
	for _, g := range groupArgs {
		ln := t.tagLabel(mm, metric.Name, g.Value)
		if _, folded := mmFold(mm)[ln]; folded {
			return node{}, t.unsupported(NoteUnsupportedCombination, "The query groups %q by %s, which the mapping (pack %s) collapses; the vendor metric has no such tag.", metric.Name, g.Value, mm.Pack)
		}
		groups = append(groups, ln)
	}
	sorted := append([]string(nil), groups...)
	sort.Strings(sorted)
	series := func(hist, counter string, by []string) (parser.Expr, error) {
		rm := m
		rm.hist, rm.counter, rm.counterFrom = hist, counter, "the mapping"
		leaf, err := t.leaf(metric, rm)
		if err != nil {
			return nil, err
		}
		return &parser.AggregateExpr{Op: parser.SUM, Expr: leaf, Grouping: by}, nil
	}
	var out parser.Expr
	switch {
	case len(op) == 3 && op[0] == 'p' && op[1] >= '0' && op[1] <= '9' && op[2] >= '0' && op[2] <= '9':
		q, _ := strconv.ParseFloat(op[1:], 64)
		in, err := series("bucket", "rate", append(append([]string(nil), groups...), "le"))
		if err != nil {
			return node{}, err
		}
		t.note(NoteHistogramQuantile, "%s of %q became histogram_quantile(%s) over the bucket rates. It interpolates inside the target's buckets, so its accuracy depends on the bucket bounds; Datadog computes percentiles from a sketch with 1%% relative error.", op, metric.Name, strconv.FormatFloat(q/100, 'g', -1, 64))
		out = call("histogram_quantile", &parser.NumberLiteral{Val: q / 100}, in)
	case op == "avg":
		sum, err := series("sum", "rate", groups)
		if err != nil {
			return node{}, err
		}
		cnt, err := series("count", "rate", groups)
		if err != nil {
			return node{}, err
		}
		t.note(NoteHistogramAverage, "avg of %q became the histogram's sum rate over its count rate: the mean of the values recorded in the window.", metric.Name)
		out = binaryExpr(parser.DIV, sum, cnt, len(groups) > 0)
	case op == "sum":
		s, err := series("sum", "count", groups)
		if err != nil {
			return node{}, err
		}
		out = s
	default:
		return node{}, t.unsupported(NoteUnsupportedFunction, "%s of the distribution %q has no translation: a Prometheus histogram keeps no %s.", op, metric.Name, op)
	}
	if mm.Scale != 1 {
		var how string
		out, how = toVendorUnit(out, mm.Scale)
		t.note(NoteMetricMapped, "The result for %q %s.", metric.Name, how)
	}
	return node{expr: out, groups: sorted}, nil
}
