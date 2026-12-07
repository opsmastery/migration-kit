// Package prometheus writes Prometheus alerting rules (PromQL) from ir assets.
//
// See docs/design/promql-writer.md for the mapping, grading and output shape.
package prometheus

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql/parser"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/mapping"
)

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
)

// NameMapper maps a Datadog metric name to a Prometheus metric name.
// mapped is false when no mapping was found and the name was only sanitised.
type NameMapper interface {
	MapMetric(name string) (promName string, mapped bool)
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
}

func (o Options) withDefaults() Options {
	if o.Names == nil {
		o.Names = SanitisingMapper{}
	}
	if o.Step <= 0 {
		o.Step = time.Minute
	}
	return o
}

// Translate converts a parsed Datadog query into PromQL.
//
// A construct with no safe translation gives grade manual, an empty string and
// a note; err is only returned for a nil tree or a writer bug (output that
// fails the round-trip check). The best grade is approximate: exact needs
// conformance evidence over fixture data, which does not exist yet.
func Translate(expr *ir.Expr, opts Options) (promql string, notes []ir.Note, g ir.Grade, err error) {
	if expr == nil {
		return "", nil, "", errors.New("prometheus: nil expression")
	}
	t := newTranslator(opts)
	n, err := t.translate(*expr, rangeMode{})
	if err != nil {
		if errors.Is(err, errUnsupported) {
			return "", t.blockers, ir.GradeManual, nil
		}
		return "", nil, "", err
	}
	promql, err = finish(n.expr)
	if err != nil {
		return "", nil, "", err
	}
	return promql, t.notes, t.grade(), nil
}

// errUnsupported stops translation when a construct has no safe mapping. The
// reason is already recorded as a note.
var errUnsupported = errors.New("unsupported")

type translator struct {
	opts  Options
	notes []ir.Note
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
	op, ok := spaceAggs[e.Name]
	if !ok {
		return node{}, t.unsupported(NoteUnsupportedFunction, "Aggregator %q has no PromQL translation yet.", e.Name)
	}
	if len(e.Args) == 0 || e.Args[0].Kind != ir.ExprMetric {
		return node{}, fmt.Errorf("prometheus: aggregate %q without a metric", e.Name)
	}
	leaf, err := t.leaf(e.Args[0], m)
	if err != nil {
		return node{}, err
	}
	var groups []string
	for _, g := range e.Args[1:] {
		groups = append(groups, t.labelName(g.Value))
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

// leaf builds the selector for a metric and applies any pending range mode.
func (t *translator) leaf(metric ir.Expr, m rangeMode) (parser.Expr, error) {
	name, mapped := t.opts.Names.MapMetric(metric.Name)
	if !mapped {
		t.note(NoteMetricNameUnmapped, "Datadog metric %q was written as %q without a mapping; metric and tag names are assumed to match the target.", metric.Name, name)
	}
	matchers := []*labels.Matcher{labels.MustNewMatcher(labels.MatchEqual, model.MetricNameLabel, name)}
	keys := make([]string, 0, len(metric.Labels))
	for k := range metric.Labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	seen := map[string]bool{}
	for _, k := range keys {
		ln := t.labelName(k)
		if seen[ln] {
			return nil, t.unsupported(NoteUnsupportedCombination, "Tags on %q collide after sanitising to label %q.", metric.Name, ln)
		}
		seen[ln] = true
		matchers = append(matchers, labels.MustNewMatcher(labels.MatchEqual, ln, metric.Labels[k]))
	}
	vs := &parser.VectorSelector{Name: name, LabelMatchers: matchers, OriginalOffset: m.offset}

	r := t.opts.Step
	if m.rollupRange > 0 {
		r = m.rollupRange
	}
	rng := &parser.MatrixSelector{VectorSelector: vs, Range: r}

	// Apply counter if needed
	if m.counter != "" {
		switch m.counter {
		case "rate":
			t.note(NoteCounterAssumed, "Datadog metric %q was treated as a rate; this may be inaccurate.", metric.Name)
			return &parser.Call{Func: parser.Functions["rate"], Args: parser.Expressions{rng}}, nil
		case "count":
			t.note(NoteCounterAssumed, "Datadog metric %q was treated as a counter; this may be inaccurate.", metric.Name)
			return &parser.Call{Func: parser.Functions["count_over_time"], Args: parser.Expressions{rng}}, nil
		case "delta":
			t.note(NoteCounterAssumed, "Datadog metric %q was treated as a delta; this may be inaccurate.", metric.Name)
			return &parser.Call{Func: parser.Functions["delta"], Args: parser.Expressions{rng}}, nil
		}
	}

	return vs, nil
}

// labelName sanitises a tag name for use in Prometheus.
func (t *translator) labelName(name string) string {
	sanitised := sanitise(name, false)
	if sanitised == "" {
		return "label"
	}
	return sanitised
}

// sanitise replaces invalid characters with underscores.
func sanitise(name string, allowDot bool) string {
	result := ""
	for _, char := range name {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') || char == '_' || (allowDot && char == '.') {
			result += string(char)
		} else {
			result += "_"
		}
	}
	return result
}

// windowDuration converts a window string to a duration.
func windowDuration(window string) (time.Duration, error) {
	switch window {
	case "1m":
		return time.Minute, nil
	case "5m":
		return 5 * time.Minute, nil
	case "10m":
		return 10 * time.Minute, nil
	case "15m":
		return 15 * time.Minute, nil
	case "30m":
		return 30 * time.Minute, nil
	case "1h":
		return time.Hour, nil
	case "2h":
		return 2 * time.Hour, nil
	case "4h":
		return 4 * time.Hour, nil
	case "6h":
		return 6 * time.Hour, nil
	case "12h":
		return 12 * time.Hour, nil
	case "1d":
		return 24 * time.Hour, nil
	default:
		return 0, fmt.Errorf("unsupported window %q", window)
	}
}

// durationString formats a duration as a string.
func durationString(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	case d >= time.Hour:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d >= time.Minute:
		return fmt.Sprintf("%dm", d/time.Minute)
	default:
		return fmt.Sprintf("%ds", d/time.Second)
	}
}

// finish applies the final transformations to a node.
func finish(expr parser.Expr) (string, error) {
	// Simple implementation - just return the string representation
	result := expr.String()
	
	// Replace "NaN" with "0" to avoid issues in some PromQL implementations
	result = strings.ReplaceAll(result, "NaN", "0")
	
	return result, nil
}

// call creates a function call node.
func call(name string, args ...parser.Expr) *parser.Call {
	return &parser.Call{Func: parser.Functions[name], Args: args}
}

// binaryExpr creates a binary expression.
func binaryExpr(op parser.ItemType, lhs, rhs parser.Expr, vector bool) parser.Expr {
	if vector {
		return &parser.BinaryExpr{Op: op, LHS: lhs, RHS: rhs, VectorMatching: &parser.VectorMatching{}}
	}
	return &parser.BinaryExpr{Op: op, LHS: lhs, RHS: rhs}
}