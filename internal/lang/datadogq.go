package lang

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/opsmastery/migration-kit/internal/ir"
)

// ParseDatadogQuery parses a Datadog metric query into an ir.Expr tree.
//
// Supported grammar (M1 subset):
//
//	query   = [timeAgg "(" window ")" ":"] expr [cmp number]
//	window  = last_<n><unit> | next_<n><unit>   (next_ for forecasts)
//	args    = arg {"," arg};  arg = string | word | keyword "=" value | expr
//	expr    = term {("+" | "-") term}
//	term    = primary {("*" | "/") primary}
//	primary = (number | "(" expr ")" | func "(" args ")" | metricQ) {"." method "(" args ")"}
//	metricQ = [spaceAgg ":"] metric "{" filters "}" ["by" "{" keys "}"]
//
// The tree uses these shapes:
//
//   - metric:    ExprMetric{Name: metric, Labels: tag filters (nil for "*"),
//     Exclude: negated filters (!env:dev); a value may hold "*" wildcards}
//   - keyword:   ExprKeyword{Name: "interval", Args: [value]}
//   - space agg: ExprAggregate{Name: "sum", Args: [metric, ExprString group keys...]}
//   - time agg:  ExprAggregate{Name: "avg", Labels: {"window": "last_5m"}, Args: [expr]}
//   - function:  ExprFunc{Name: "abs", Args: [...]}
//   - method:    ExprFunc{Name: "rollup", Args: [receiver, args...]}
//   - operators: ExprBinary{Name: "+", ">", ..., Args: [lhs, rhs]}
//
// Anything outside the subset (unknown functions, key wildcards, boolean
// tag syntax, trailing input) returns an error rather than a guessed tree,
// so callers can grade the asset manual with a note.
func ParseDatadogQuery(query string) (*ir.Expr, error) {
	if strings.TrimSpace(query) == "" {
		return nil, fmt.Errorf("empty query")
	}
	toks, err := lexDatadog(query)
	if err != nil {
		return nil, err
	}
	p := &ddParser{toks: toks}
	expr, err := p.parseQuery()
	if err != nil {
		return nil, err
	}
	if t := p.peek(); t.kind != tokEOF {
		return nil, fmt.Errorf("unexpected %q at position %d", t.text, t.pos)
	}
	return expr, nil
}

// Time aggregators allowed in the monitor prefix, e.g. avg(last_5m):.
var ddTimeAggs = map[string]bool{"avg": true, "sum": true, "min": true, "max": true, "last": true}

// Space aggregators allowed before a metric name, e.g. sum:metric{*}.
// Percentiles (p50, p95, ...) are accepted separately by isPercentile.
var ddSpaceAggs = map[string]bool{"avg": true, "sum": true, "min": true, "max": true}

// Methods allowed after a metric query, e.g. .as_count() or .rollup(sum, 60).
var ddMethods = map[string]bool{"as_count": true, "as_rate": true, "rollup": true, "fill": true}

// Functions that wrap a query, e.g. abs(sum:metric{*}).
var ddFunctions = map[string]bool{
	"abs": true, "log2": true, "log10": true, "cumsum": true, "integral": true,
	"per_second": true, "per_minute": true, "per_hour": true,
	"dt": true, "diff": true, "derivative": true, "monotonic_diff": true,
	"default_zero": true, "clamp_min": true, "clamp_max": true,
	"cutoff_min": true, "cutoff_max": true,
	"count_nonzero": true, "count_not_null": true,
	"top": true, "top_offset": true,
	"hour_before": true, "day_before": true, "week_before": true, "month_before": true,
	"timeshift": true,
	"ewma_3":    true, "ewma_5": true, "ewma_10": true, "ewma_20": true,
	"median_3": true, "median_5": true, "median_7": true, "median_9": true,
	"anomalies": true, "outliers": true, "forecast": true,
	"robust_trend": true, "trend_line": true, "piecewise_constant": true,
}

// Comparison operators allowed after a monitor query.
var ddComparisons = map[string]bool{">": true, ">=": true, "<": true, "<=": true, "==": true, "!=": true}

// isPercentile reports whether s is a distribution percentile aggregator such as p95.
func isPercentile(s string) bool {
	if len(s) < 2 || s[0] != 'p' {
		return false
	}
	for _, r := range s[1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// isWindow reports whether s is a monitor evaluation window such as last_5m.
func isWindow(s string) bool {
	rest, ok := strings.CutPrefix(s, "last_")
	if !ok {
		rest, ok = strings.CutPrefix(s, "next_")
	}
	if !ok || len(rest) < 2 {
		return false
	}
	digits, unit := rest[:len(rest)-1], rest[len(rest)-1]
	if !strings.ContainsRune("smhdw", rune(unit)) {
		return false
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// ---- lexer ----

type tokKind int

const (
	tokEOF tokKind = iota
	tokIdent
	tokNumber
	tokString
	tokBraces // raw text between { and }
	tokPunct
)

type token struct {
	kind tokKind
	text string
	pos  int
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || isDigit(c) || c == '.'
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// lexDatadog splits a query into tokens. Tag blocks are kept whole as
// tokBraces so the colons inside {key:value} never reach the parser.
func lexDatadog(src string) ([]token, error) {
	var toks []token
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '{':
			end := strings.IndexByte(src[i+1:], '}')
			if end < 0 {
				return nil, fmt.Errorf("unclosed '{' at position %d", i)
			}
			inner := src[i+1 : i+1+end]
			if strings.ContainsRune(inner, '{') {
				return nil, fmt.Errorf("nested '{' at position %d", i)
			}
			toks = append(toks, token{tokBraces, inner, i})
			i += end + 2
		case c == '}':
			return nil, fmt.Errorf("unexpected '}' at position %d", i)
		case c == '\'' || c == '"':
			end := strings.IndexByte(src[i+1:], c)
			if end < 0 {
				return nil, fmt.Errorf("unclosed string at position %d", i)
			}
			toks = append(toks, token{tokString, src[i+1 : i+1+end], i})
			i += end + 2
		case isDigit(c) || (c == '.' && i+1 < len(src) && isDigit(src[i+1])):
			start := i
			for i < len(src) && (isDigit(src[i]) || src[i] == '.') {
				i++
			}
			text := src[start:i]
			if _, err := strconv.ParseFloat(text, 64); err != nil {
				return nil, fmt.Errorf("invalid number %q at position %d", text, start)
			}
			toks = append(toks, token{tokNumber, text, start})
		case isIdentStart(c):
			start := i
			for i < len(src) && isIdentPart(src[i]) {
				i++
			}
			toks = append(toks, token{tokIdent, src[start:i], start})
		default:
			if i+1 < len(src) {
				if two := src[i : i+2]; two == ">=" || two == "<=" || two == "==" || two == "!=" {
					toks = append(toks, token{tokPunct, two, i})
					i += 2
					continue
				}
			}
			if strings.IndexByte("()<>,:+-*/.=", c) < 0 {
				return nil, fmt.Errorf("unexpected character %q at position %d", c, i)
			}
			toks = append(toks, token{tokPunct, string(c), i})
			i++
		}
	}
	return append(toks, token{tokEOF, "", len(src)}), nil
}

// ---- parser ----

type ddParser struct {
	toks []token
	i    int
}

func (p *ddParser) peek() token { return p.peekAt(0) }

func (p *ddParser) peekAt(n int) token {
	if p.i+n < len(p.toks) {
		return p.toks[p.i+n]
	}
	return p.toks[len(p.toks)-1] // EOF
}

func (p *ddParser) next() token {
	t := p.peek()
	if t.kind != tokEOF {
		p.i++
	}
	return t
}

func (p *ddParser) isPunct(s string) bool {
	t := p.peek()
	return t.kind == tokPunct && t.text == s
}

func (p *ddParser) expectPunct(s string) error {
	t := p.next()
	if t.kind != tokPunct || t.text != s {
		return fmt.Errorf("expected %q at position %d, got %q", s, t.pos, t.text)
	}
	return nil
}

// parseQuery handles the optional monitor prefix and threshold.
func (p *ddParser) parseQuery() (*ir.Expr, error) {
	agg, window := p.monitorPrefix()
	expr, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if agg != "" {
		expr = &ir.Expr{Kind: ir.ExprAggregate, Name: agg, Labels: map[string]string{"window": window}, Args: []ir.Expr{*expr}}
	}
	if t := p.peek(); t.kind == tokPunct && ddComparisons[t.text] {
		p.next()
		rhs, err := p.parseNumber()
		if err != nil {
			return nil, fmt.Errorf("threshold after %q: %w", t.text, err)
		}
		expr = binary(t.text, expr, rhs)
	}
	return expr, nil
}

// monitorPrefix consumes "agg(last_Nu):" if present.
func (p *ddParser) monitorPrefix() (agg, window string) {
	a, open, w, closing, colon := p.peekAt(0), p.peekAt(1), p.peekAt(2), p.peekAt(3), p.peekAt(4)
	if a.kind == tokIdent && ddTimeAggs[a.text] &&
		open.kind == tokPunct && open.text == "(" &&
		w.kind == tokIdent && isWindow(w.text) &&
		closing.kind == tokPunct && closing.text == ")" &&
		colon.kind == tokPunct && colon.text == ":" {
		p.i += 5
		return a.text, w.text
	}
	return "", ""
}

func (p *ddParser) parseExpr() (*ir.Expr, error) {
	return p.parseBinary(p.parseTerm, "+", "-")
}

func (p *ddParser) parseTerm() (*ir.Expr, error) {
	return p.parseBinary(p.parsePrimary, "*", "/")
}

// parseBinary parses a left-associative chain of operand (op operand)*.
func (p *ddParser) parseBinary(operand func() (*ir.Expr, error), ops ...string) (*ir.Expr, error) {
	left, err := operand()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t.kind != tokPunct || (t.text != ops[0] && t.text != ops[1]) {
			return left, nil
		}
		p.next()
		right, err := operand()
		if err != nil {
			return nil, err
		}
		left = binary(t.text, left, right)
	}
}

func (p *ddParser) parsePrimary() (*ir.Expr, error) {
	t := p.peek()
	var expr *ir.Expr
	var err error
	switch {
	case t.kind == tokNumber || (t.kind == tokPunct && t.text == "-"):
		expr, err = p.parseNumber()
	case t.kind == tokPunct && t.text == "(":
		p.next()
		if expr, err = p.parseExpr(); err == nil {
			err = p.expectPunct(")")
		}
	case t.kind == tokIdent:
		expr, err = p.parseIdentExpr()
	default:
		err = fmt.Errorf("unexpected %q at position %d", t.text, t.pos)
	}
	if err != nil {
		return nil, err
	}
	return p.parseMethods(expr)
}

// parseIdentExpr parses a function call or a metric query.
func (p *ddParser) parseIdentExpr() (*ir.Expr, error) {
	name := p.peek()
	after := p.peekAt(1)
	switch {
	case after.kind == tokPunct && after.text == "(":
		if !ddFunctions[name.text] {
			return nil, fmt.Errorf("unsupported function %q at position %d", name.text, name.pos)
		}
		p.i += 2
		args, err := p.parseArgs()
		if err != nil {
			return nil, fmt.Errorf("%s(): %w", name.text, err)
		}
		return &ir.Expr{Kind: ir.ExprFunc, Name: name.text, Args: args}, nil
	case after.kind == tokPunct && after.text == ":":
		if !ddSpaceAggs[name.text] && !isPercentile(name.text) {
			return nil, fmt.Errorf("unsupported aggregator %q at position %d", name.text, name.pos)
		}
		p.i += 2
		return p.parseMetricQuery(name.text)
	case after.kind == tokBraces:
		return p.parseMetricQuery("")
	default:
		return nil, fmt.Errorf("expected '(', ':' or '{' after %q at position %d", name.text, name.pos)
	}
}

// parseMetricQuery parses metric{filters} [by {keys}], wrapped in an
// aggregate node when agg is set.
func (p *ddParser) parseMetricQuery(agg string) (*ir.Expr, error) {
	name := p.next()
	if name.kind != tokIdent {
		return nil, fmt.Errorf("expected metric name at position %d, got %q", name.pos, name.text)
	}
	tags := p.next()
	if tags.kind != tokBraces {
		return nil, fmt.Errorf("expected '{' after metric %q at position %d", name.text, tags.pos)
	}
	labels, exclude, err := parseTagFilters(tags.text)
	if err != nil {
		return nil, fmt.Errorf("metric %q: %w", name.text, err)
	}
	metric := ir.Expr{Kind: ir.ExprMetric, Name: name.text, Labels: labels, Exclude: exclude}

	var groups []ir.Expr
	if t := p.peek(); t.kind == tokIdent && t.text == "by" {
		p.next()
		keys := p.next()
		if keys.kind != tokBraces {
			return nil, fmt.Errorf("expected '{' after 'by' at position %d", keys.pos)
		}
		if groups, err = parseGroupKeys(keys.text); err != nil {
			return nil, err
		}
		if agg == "" {
			return nil, fmt.Errorf("'by' at position %d needs a space aggregator such as sum", t.pos)
		}
	}
	if agg == "" {
		return &metric, nil
	}
	return &ir.Expr{Kind: ir.ExprAggregate, Name: agg, Args: append([]ir.Expr{metric}, groups...)}, nil
}

// parseMethods applies any chained .method(args) calls to expr.
func (p *ddParser) parseMethods(expr *ir.Expr) (*ir.Expr, error) {
	for p.isPunct(".") {
		dot := p.next()
		name := p.next()
		if name.kind != tokIdent || !ddMethods[name.text] {
			return nil, fmt.Errorf("unsupported method %q at position %d", name.text, dot.pos)
		}
		if err := p.expectPunct("("); err != nil {
			return nil, err
		}
		args, err := p.parseArgs()
		if err != nil {
			return nil, fmt.Errorf(".%s(): %w", name.text, err)
		}
		expr = &ir.Expr{Kind: ir.ExprFunc, Name: name.text, Args: append([]ir.Expr{*expr}, args...)}
	}
	return expr, nil
}

// parseArgs parses a comma-separated argument list up to and including ")".
func (p *ddParser) parseArgs() ([]ir.Expr, error) {
	var args []ir.Expr
	if p.isPunct(")") {
		p.next()
		return args, nil
	}
	for {
		arg, err := p.parseArg()
		if err != nil {
			return nil, err
		}
		args = append(args, *arg)
		if p.isPunct(")") {
			p.next()
			return args, nil
		}
		if err := p.expectPunct(","); err != nil {
			return nil, err
		}
	}
}

// parseArg parses one argument: a quoted string, a bare word such as
// rollup(avg) or fill(null), a keyword argument (interval='60m'), or an
// expression.
func (p *ddParser) parseArg() (*ir.Expr, error) {
	t := p.peek()
	if eq := p.peekAt(1); t.kind == tokIdent && eq.kind == tokPunct && eq.text == "=" {
		p.i += 2
		v, err := p.parseArg()
		if err != nil {
			return nil, fmt.Errorf("keyword %s: %w", t.text, err)
		}
		if v.Kind == ir.ExprKeyword {
			return nil, fmt.Errorf("keyword %s at position %d: value is another keyword", t.text, t.pos)
		}
		return &ir.Expr{Kind: ir.ExprKeyword, Name: t.text, Args: []ir.Expr{*v}}, nil
	}
	if t.kind == tokString {
		p.next()
		return &ir.Expr{Kind: ir.ExprString, Value: t.text}, nil
	}
	if after := p.peekAt(1); t.kind == tokIdent && after.kind == tokPunct && (after.text == "," || after.text == ")") {
		p.next()
		return &ir.Expr{Kind: ir.ExprString, Value: t.text}, nil
	}
	return p.parseExpr()
}

// parseNumber parses an optionally negative numeric literal.
func (p *ddParser) parseNumber() (*ir.Expr, error) {
	sign := ""
	if p.isPunct("-") {
		p.next()
		sign = "-"
	}
	t := p.next()
	if t.kind != tokNumber {
		return nil, fmt.Errorf("expected number at position %d, got %q", t.pos, t.text)
	}
	return &ir.Expr{Kind: ir.ExprNumber, Value: sign + t.text}, nil
}

func binary(op string, lhs, rhs *ir.Expr) *ir.Expr {
	return &ir.Expr{Kind: ir.ExprBinary, Name: op, Args: []ir.Expr{*lhs, *rhs}}
}

// parseTagFilters parses the inside of a tag block. "*" means no filter.
// Supported: key:value equality, negated !key:value (or -key:value) and
// "*" wildcards in values. Other forms return an error so they are never
// translated as something they are not.
func parseTagFilters(s string) (map[string]string, map[string][]string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil, fmt.Errorf("empty tag filter (use {*} for no filter)")
	}
	if s == "*" {
		return nil, nil, nil
	}
	var labels map[string]string
	var exclude map[string][]string
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if strings.ContainsAny(part, " \t()") {
			return nil, nil, fmt.Errorf("unsupported tag filter %q: boolean tag syntax is not handled yet", part)
		}
		negated := false
		if rest, ok := strings.CutPrefix(part, "!"); ok {
			part, negated = rest, true
		} else if rest, ok := strings.CutPrefix(part, "-"); ok {
			part, negated = rest, true
		}
		key, value, ok := strings.Cut(part, ":")
		if !ok || key == "" || value == "" {
			return nil, nil, fmt.Errorf("unsupported tag filter %q: only key:value filters are handled", part)
		}
		if strings.ContainsAny(key, "*!") || strings.HasPrefix(value, "!") {
			return nil, nil, fmt.Errorf("unsupported tag filter %q: wildcards and negation are handled only in values and before the key", part)
		}
		if value == "*" {
			return nil, nil, fmt.Errorf("unsupported tag filter %q: a tag-presence filter is not handled yet", part)
		}
		if negated {
			if exclude == nil {
				exclude = map[string][]string{}
			}
			for _, v := range exclude[key] {
				if v == value {
					return nil, nil, fmt.Errorf("unsupported tag filter: !%s:%s appears more than once", key, value)
				}
			}
			exclude[key] = append(exclude[key], value)
			continue
		}
		if _, dup := labels[key]; dup {
			return nil, nil, fmt.Errorf("unsupported tag filter: key %q appears more than once", key)
		}
		if labels == nil {
			labels = map[string]string{}
		}
		labels[key] = value
	}
	for k := range exclude {
		if _, both := labels[k]; both {
			return nil, nil, fmt.Errorf("unsupported tag filter: key %q is both required and excluded", k)
		}
	}
	return labels, exclude, nil
}

// parseGroupKeys parses the inside of a "by {...}" block into string nodes.
func parseGroupKeys(s string) ([]ir.Expr, error) {
	var keys []ir.Expr
	for k := range strings.SplitSeq(s, ",") {
		k = strings.TrimSpace(k)
		if k == "" || strings.ContainsAny(k, " \t:*") {
			return nil, fmt.Errorf("invalid group-by key %q", k)
		}
		keys = append(keys, ir.Expr{Kind: ir.ExprString, Value: k})
	}
	return keys, nil
}
