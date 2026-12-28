package lang

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Datadog log and span search, and the monitor queries built on it.
//
// Ported from the archived opsmastery/omk (internal/ddquery/logs.go). The
// search grammar is the one Datadog's log explorer, log monitors and
// trace-analytics monitors share:
//
//	search = or
//	or     = and {"OR" and}
//	and    = unary {["AND"] unary}
//	unary  = ("NOT" | "-") unary | "(" or ")" | phrase | term
//	term   = word | key ":" value
//	value  = word | phrase | "(" word {["OR"] word} ")" | "[" lo "TO" hi "]"
//	       | (">" | ">=" | "<" | "<=") word
//
// Keys that start with @ are attributes; other keys are reserved attributes
// (service, env, host, status, source) or tags. A value may hold * wildcards.
// An empty search or * matches everything.

// SearchExpr is a node of a parsed search. A nil SearchExpr matches
// everything.
type SearchExpr interface{ searchExpr() }

// SearchAnd requires every part (whitespace or AND between terms).
type SearchAnd struct{ Parts []SearchExpr }

// SearchOr requires any part.
type SearchOr struct{ Parts []SearchExpr }

// SearchNot negates a part (NOT x or -x).
type SearchNot struct{ X SearchExpr }

// SearchTerm is one search term. Key is empty for free text.
type SearchTerm struct {
	Key string
	// Op is ":" for a match (Values holds one or more alternatives), or
	// ">", ">=", "<", "<=", or "range" (Values holds low and high).
	Op     string
	Values []string
	// Quoted marks free text written as a "phrase".
	Quoted bool
}

func (SearchAnd) searchExpr()  {}
func (SearchOr) searchExpr()   {}
func (SearchNot) searchExpr()  {}
func (SearchTerm) searchExpr() {}

// HasWildcard reports whether a search value uses * matching.
func HasWildcard(v string) bool { return strings.Contains(v, "*") }

var templateVariableRE = regexp.MustCompile(`^\$[A-Za-z_][A-Za-z0-9_]*$`)

// IsTemplateVariable reports whether a search value is a whole dashboard
// template variable, such as $env.
func IsTemplateVariable(v string) bool { return templateVariableRE.MatchString(v) }

// ParseDatadogSearch parses Datadog log or span search syntax, for example
// service:web env:prod status:error @http.status_code:>=500 -@user.id:123 "timeout".
func ParseDatadogSearch(q string) (SearchExpr, error) {
	p := &searchParser{src: q}
	p.skipSpace()
	if p.pos == len(p.src) || strings.TrimSpace(q) == "*" {
		return nil, nil
	}
	e, err := p.or()
	if err != nil {
		return nil, err
	}
	p.skipSpace()
	if p.pos < len(p.src) {
		return nil, p.errorf("unexpected %q", p.src[p.pos:])
	}
	return e, nil
}

// SearchTokenKind says what a word or phrase of a search is.
type SearchTokenKind int

// The kinds of SearchToken.
const (
	// SearchWord is a free-text word: a whole term without a key.
	SearchWord SearchTokenKind = iota
	// SearchPhrase is a quoted free-text phrase.
	SearchPhrase
	// SearchKey is the key of key:value.
	SearchKey
	// SearchValue is the one unquoted value of key:value.
	SearchValue
	// SearchQuotedValue is a quoted value, alone or in a value group.
	SearchQuotedValue
	// SearchGroupValue is an unquoted value in key:(a OR b).
	SearchGroupValue
	// SearchRangeBound is a bound of key:[low TO high].
	SearchRangeBound
	// SearchComparisonValue is the value of key:>value and the like.
	SearchComparisonValue
)

// SearchToken is one word or phrase of a search as written: what it is and
// where it stands. The text is search[Start:End], quotes included.
type SearchToken struct {
	Kind SearchTokenKind
	// Key is the key a value, range bound or comparison value belongs to.
	Key        string
	Start, End int
}

// ScanDatadogSearch returns the words and phrases of a search in the order
// they are written, read by the same parser as ParseDatadogSearch. A caller
// that rewrites part of a search uses it to tell a term from text that only
// looks like one, such as a word inside a quoted phrase.
func ScanDatadogSearch(q string) ([]SearchToken, error) {
	var toks []SearchToken
	p := &searchParser{src: q, toks: &toks}
	p.skipSpace()
	if p.pos == len(p.src) || strings.TrimSpace(q) == "*" {
		return nil, nil
	}
	if _, err := p.or(); err != nil {
		return nil, err
	}
	p.skipSpace()
	if p.pos < len(p.src) {
		return nil, p.errorf("unexpected %q", p.src[p.pos:])
	}
	return toks, nil
}

// Event monitor sources and the signal each reads.
const (
	SourceLogs           = "logs"
	SourceTraceAnalytics = "trace-analytics"
)

// ErrNotEventMonitor is returned for a query that is not a logs(...) or
// trace-analytics(...) monitor query, such as a metric query.
var ErrNotEventMonitor = errors.New("not a logs(...) or trace-analytics(...) monitor query")

// EventMonitor is a parsed log or trace-analytics monitor query:
//
//	logs("service:web status:error").index("*").rollup("count").by("service").last("5m") > 100
//	trace-analytics("service:ad @duration:>2s").rollup("count").last("5m") > 20
type EventMonitor struct {
	// Source is SourceLogs or SourceTraceAnalytics.
	Source string
	// Search is the search as written, and Query its parsed form (nil
	// when the search matches everything).
	Search string
	Query  SearchExpr
	// Indexes are the log indexes the monitor reads; "*" is all of them.
	Indexes []string
	// Rollup is count (the default), cardinality, avg, sum, min, max,
	// median or pcNN; Measure is its attribute, such as @duration.
	Rollup  string
	Measure string
	By      []string
	// Window is the evaluation window as written in .last(), such as 5m.
	Window string
	// Comparator and Threshold are the alert condition, Threshold as written.
	Comparator string
	Threshold  string
}

var windowRE = regexp.MustCompile(`^[1-9][0-9]*[smhdw]$`)

// ParseDatadogEventMonitor parses a log or trace-analytics monitor query.
// It returns ErrNotEventMonitor (wrapped) when the query is not one, and a
// syntax error otherwise.
func ParseDatadogEventMonitor(q string) (*EventMonitor, error) {
	return parseEvent(q, true)
}

// ParseDatadogEventQuery parses the query of a dashboard widget that reads
// logs or spans, in monitor syntax without a window or threshold:
//
//	logs("status:error").index("*").rollup("count").by("service")
//
// The reader writes this form for widget queries. A .last() window is
// accepted; a threshold is not.
func ParseDatadogEventQuery(q string) (*EventMonitor, error) {
	return parseEvent(q, false)
}

func parseEvent(q string, monitor bool) (*EventMonitor, error) {
	p := &searchParser{src: q}
	source := p.sourceName()
	if (source != SourceLogs && source != SourceTraceAnalytics) || !p.eat('(') {
		return nil, fmt.Errorf("%w", ErrNotEventMonitor)
	}
	m := &EventMonitor{Source: source}
	args, err := p.stringArgs()
	if err != nil {
		return nil, err
	}
	if len(args) != 1 {
		return nil, p.errorf("%s() takes one search string", source)
	}
	m.Search = args[0]
	if m.Query, err = ParseDatadogSearch(m.Search); err != nil {
		return nil, fmt.Errorf("search %q: %w", m.Search, err)
	}
	for p.eat('.') {
		name := p.sourceName()
		if !p.eat('(') {
			return nil, p.errorf("expected ( after .%s", name)
		}
		args, err := p.stringArgs()
		if err != nil {
			return nil, err
		}
		switch name {
		case "index":
			m.Indexes = append(m.Indexes, args...)
		case "rollup":
			if len(args) == 0 || len(args) > 2 {
				return nil, p.errorf(".rollup() takes a method and an optional attribute")
			}
			m.Rollup = args[0]
			if len(args) == 2 {
				m.Measure = args[1]
			}
		case "by":
			for _, a := range args {
				for _, g := range strings.Split(a, ",") {
					if g = strings.TrimSpace(g); g != "" {
						m.By = append(m.By, g)
					}
				}
			}
		case "last":
			if len(args) != 1 {
				return nil, p.errorf(".last() takes one window")
			}
			m.Window = args[0]
		default:
			return nil, p.errorf("unknown monitor method .%s()", name)
		}
	}
	p.skipSpace()
	for _, op := range []string{">=", "<=", "==", "!=", ">", "<"} {
		if !monitor {
			break
		}
		if strings.HasPrefix(p.src[p.pos:], op) {
			p.pos += len(op)
			n, ok := p.number()
			if !ok {
				return nil, p.errorf("expected a threshold after %s", op)
			}
			m.Comparator, m.Threshold = op, n
			break
		}
	}
	p.skipSpace()
	if p.pos < len(p.src) {
		return nil, p.errorf("unexpected %q", p.src[p.pos:])
	}
	if m.Window == "" && monitor {
		return nil, p.errorf("the monitor has no .last() window")
	}
	if m.Window != "" && !windowRE.MatchString(m.Window) {
		return nil, p.errorf("window %q is not a duration such as 5m", m.Window)
	}
	if m.Rollup == "" {
		m.Rollup = "count"
	}
	return m, nil
}

// searchParser reads search and monitor syntax. It is separate from the
// metric query lexer: search words hold characters (., @, -, *) that are
// operators in metric queries.
type searchParser struct {
	src string
	pos int
	// toks, when set, collects the words and phrases read.
	toks *[]SearchToken
}

// record notes the word or phrase read from start to the current position.
func (p *searchParser) record(kind SearchTokenKind, key string, start int) {
	if p.toks != nil {
		*p.toks = append(*p.toks, SearchToken{Kind: kind, Key: key, Start: start, End: p.pos})
	}
}

func (p *searchParser) errorf(format string, args ...any) error {
	return fmt.Errorf("at %d: %s", p.pos, fmt.Sprintf(format, args...))
}

func (p *searchParser) skipSpace() {
	for p.pos < len(p.src) && strings.IndexByte(" \t\n\r", p.src[p.pos]) >= 0 {
		p.pos++
	}
}

// peek skips space and returns the next byte, or 0 at the end.
func (p *searchParser) peek() byte {
	p.skipSpace()
	return p.peekRaw()
}

// peekRaw returns the next byte without skipping space.
func (p *searchParser) peekRaw() byte {
	if p.pos < len(p.src) {
		return p.src[p.pos]
	}
	return 0
}

func (p *searchParser) eat(c byte) bool {
	if p.peek() == c {
		p.pos++
		return true
	}
	return false
}

// keyword consumes kw (upper case, as Datadog requires) when it stands
// alone: followed by space, "(", or the end.
func (p *searchParser) keyword(kw string) bool {
	p.skipSpace()
	rest := p.src[p.pos:]
	if strings.HasPrefix(rest, kw) && (len(rest) == len(kw) || rest[len(kw)] == ' ' || rest[len(kw)] == '(') {
		p.pos += len(kw)
		return true
	}
	return false
}

func (p *searchParser) atKeyword(kw string) bool {
	save := p.pos
	ok := p.keyword(kw)
	p.pos = save
	return ok
}

// sourceName reads a function or method name: letters, digits, _ and -.
func (p *searchParser) sourceName() string {
	p.skipSpace()
	start := p.pos
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c != '_' && c != '-' && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			break
		}
		p.pos++
	}
	return p.src[start:p.pos]
}

func (p *searchParser) number() (string, bool) {
	p.skipSpace()
	start := p.pos
	if c := p.peekRaw(); c == '-' || c == '+' {
		p.pos++
	}
	for p.pos < len(p.src) && strings.IndexByte("0123456789.eE", p.src[p.pos]) >= 0 {
		p.pos++
	}
	text := p.src[start:p.pos]
	if _, err := strconv.ParseFloat(text, 64); err != nil {
		p.pos = start
		return "", false
	}
	return text, true
}

// stringArgs reads quoted, comma-separated arguments up to the closing ).
func (p *searchParser) stringArgs() ([]string, error) {
	var out []string
	for {
		if p.eat(')') {
			return out, nil
		}
		c := p.peek()
		if c != '"' && c != '\'' {
			return nil, p.errorf("expected a quoted argument")
		}
		s, err := p.quoted(c)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
		p.eat(',')
	}
}

// quoted reads a string in quote characters q; backslash escapes the next
// character.
func (p *searchParser) quoted(q byte) (string, error) {
	p.pos++ // opening quote
	var b strings.Builder
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c == '\\' && p.pos+1 < len(p.src) {
			b.WriteByte(p.src[p.pos+1])
			p.pos += 2
			continue
		}
		if c == q {
			p.pos++
			return b.String(), nil
		}
		b.WriteByte(c)
		p.pos++
	}
	return "", p.errorf("unterminated quote")
}

func (p *searchParser) or() (SearchExpr, error) {
	first, err := p.and()
	if err != nil {
		return nil, err
	}
	parts := []SearchExpr{first}
	for p.keyword("OR") {
		e, err := p.and()
		if err != nil {
			return nil, err
		}
		parts = append(parts, e)
	}
	if len(parts) == 1 {
		return first, nil
	}
	return SearchOr{Parts: parts}, nil
}

func (p *searchParser) and() (SearchExpr, error) {
	var parts []SearchExpr
	for {
		if c := p.peek(); c == 0 || c == ')' || p.atKeyword("OR") {
			break
		}
		p.keyword("AND")
		e, err := p.unary()
		if err != nil {
			return nil, err
		}
		parts = append(parts, e)
	}
	switch len(parts) {
	case 0:
		return nil, p.errorf("expected a search term")
	case 1:
		return parts[0], nil
	}
	return SearchAnd{Parts: parts}, nil
}

func (p *searchParser) unary() (SearchExpr, error) {
	if p.keyword("NOT") {
		x, err := p.unary()
		if err != nil {
			return nil, err
		}
		return SearchNot{X: x}, nil
	}
	switch p.peek() {
	case '-':
		p.pos++
		x, err := p.unary()
		if err != nil {
			return nil, err
		}
		return SearchNot{X: x}, nil
	case '(':
		p.pos++
		e, err := p.or()
		if err != nil {
			return nil, err
		}
		if !p.eat(')') {
			return nil, p.errorf("expected )")
		}
		return e, nil
	case '"':
		start := p.pos
		s, err := p.quoted('"')
		if err != nil {
			return nil, err
		}
		p.record(SearchPhrase, "", start)
		return SearchTerm{Op: ":", Values: []string{s}, Quoted: true}, nil
	}
	return p.term()
}

// word reads up to space or one of stops. Backslash escapes the next
// character.
func (p *searchParser) word(stops string) string {
	var b strings.Builder
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if c == '\\' && p.pos+1 < len(p.src) {
			b.WriteByte(p.src[p.pos+1])
			p.pos += 2
			continue
		}
		if strings.IndexByte(" \t\n\r", c) >= 0 || strings.IndexByte(stops, c) >= 0 {
			break
		}
		b.WriteByte(c)
		p.pos++
	}
	return b.String()
}

func (p *searchParser) term() (SearchExpr, error) {
	p.skipSpace()
	start := p.pos
	w := p.word(":()")
	if w == "" {
		return nil, p.errorf("expected a search term")
	}
	if p.peekRaw() != ':' {
		p.record(SearchWord, "", start)
		return SearchTerm{Op: ":", Values: []string{w}}, nil
	}
	p.record(SearchKey, "", start)
	p.pos++ // ':'
	key := w
	c := p.peekRaw()
	start = p.pos
	switch c {
	case '"':
		s, err := p.quoted('"')
		if err != nil {
			return nil, err
		}
		p.record(SearchQuotedValue, key, start)
		return SearchTerm{Key: key, Op: ":", Values: []string{s}}, nil
	case '(':
		p.pos++
		var vals []string
		for {
			p.skipSpace()
			if p.eat(')') {
				break
			}
			if p.keyword("OR") {
				continue
			}
			if p.pos == len(p.src) {
				return nil, p.errorf("expected ) to close the values of %s", key)
			}
			var v string
			start, kind := p.pos, SearchGroupValue
			if p.peekRaw() == '"' {
				s, err := p.quoted('"')
				if err != nil {
					return nil, err
				}
				v, kind = s, SearchQuotedValue
			} else {
				v = p.word("()")
			}
			if v == "" {
				return nil, p.errorf("expected a value in %s:(...)", key)
			}
			p.record(kind, key, start)
			vals = append(vals, v)
		}
		if len(vals) == 0 {
			return nil, p.errorf("empty value list for %s", key)
		}
		return SearchTerm{Key: key, Op: ":", Values: vals}, nil
	case '[':
		p.pos++
		p.skipSpace()
		start = p.pos
		lo := p.word("]")
		p.record(SearchRangeBound, key, start)
		if !p.keyword("TO") {
			return nil, p.errorf("expected TO in the range for %s", key)
		}
		p.skipSpace()
		start = p.pos
		hi := p.word("]")
		p.record(SearchRangeBound, key, start)
		if !p.eat(']') || lo == "" || hi == "" {
			return nil, p.errorf("expected [low TO high] for %s", key)
		}
		return SearchTerm{Key: key, Op: "range", Values: []string{lo, hi}}, nil
	case '>', '<':
		op := string(c)
		p.pos++
		if p.peekRaw() == '=' {
			op += "="
			p.pos++
		}
		start = p.pos
		v := p.word("()")
		if v == "" {
			return nil, p.errorf("expected a value after %s%s", key, op)
		}
		p.record(SearchComparisonValue, key, start)
		return SearchTerm{Key: key, Op: op, Values: []string{v}}, nil
	}
	v := p.word("()")
	if v == "" {
		return nil, p.errorf("expected a value for %s", key)
	}
	p.record(SearchValue, key, start)
	return SearchTerm{Key: key, Op: ":", Values: []string{v}}, nil
}
