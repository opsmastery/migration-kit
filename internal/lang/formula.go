package lang

import (
	"fmt"
	"strings"

	"github.com/opsmastery/migration-kit/internal/ir"
)

// ParseDatadogFormula parses a dashboard formula such as "100 * a / b" or
// "abs(a - b)" into an ir.Expr whose leaves are the trees of the named
// queries. The result has the same shapes as ParseDatadogQuery's, so the
// PromQL writer translates and grades it the same way.
//
// Grammar: expr = term {("+"|"-") term}; term = factor {("*"|"/") factor};
// factor = number | name | "-" factor | "(" expr ")" | func "(" args ")".
// A name that is not one of queries is an error; so is a function that is
// not a known Datadog function.
func ParseDatadogFormula(formula string, queries map[string]*ir.Expr) (*ir.Expr, error) {
	if strings.TrimSpace(formula) == "" {
		return nil, fmt.Errorf("empty formula")
	}
	toks, err := lexDatadog(formula)
	if err != nil {
		return nil, err
	}
	for _, t := range toks {
		if t.kind == tokBraces {
			return nil, fmt.Errorf("formula %q: unexpected tag block at position %d", formula, t.pos)
		}
	}
	p := &formulaParser{toks: toks, queries: queries, src: formula}
	e, err := p.expr()
	if err != nil {
		return nil, err
	}
	if t := p.peek(); t.kind != tokEOF {
		return nil, fmt.Errorf("formula %q: unexpected %q at position %d", formula, t.text, t.pos)
	}
	return e, nil
}

type formulaParser struct {
	toks    []token
	i       int
	queries map[string]*ir.Expr
	src     string
}

func (p *formulaParser) peek() token {
	if p.i < len(p.toks) {
		return p.toks[p.i]
	}
	return token{kind: tokEOF, pos: len(p.src)}
}

func (p *formulaParser) next() token { t := p.peek(); p.i++; return t }

func (p *formulaParser) isPunct(s string) bool {
	t := p.peek()
	return t.kind == tokPunct && t.text == s
}

func (p *formulaParser) expr() (*ir.Expr, error) { return p.binary(p.term, "+", "-") }

func (p *formulaParser) term() (*ir.Expr, error) { return p.binary(p.factor, "*", "/") }

func (p *formulaParser) binary(operand func() (*ir.Expr, error), ops ...string) (*ir.Expr, error) {
	lhs, err := operand()
	if err != nil {
		return nil, err
	}
	for {
		matched := ""
		for _, op := range ops {
			if p.isPunct(op) {
				matched = op
			}
		}
		if matched == "" {
			return lhs, nil
		}
		p.next()
		rhs, err := operand()
		if err != nil {
			return nil, err
		}
		lhs = binary(matched, lhs, rhs)
	}
}

func (p *formulaParser) factor() (*ir.Expr, error) {
	t := p.peek()
	switch {
	case t.kind == tokNumber:
		p.next()
		return &ir.Expr{Kind: ir.ExprNumber, Value: t.text}, nil
	case t.kind == tokPunct && t.text == "-":
		p.next()
		if n := p.peek(); n.kind == tokNumber {
			p.next()
			return &ir.Expr{Kind: ir.ExprNumber, Value: "-" + n.text}, nil
		}
		inner, err := p.factor()
		if err != nil {
			return nil, err
		}
		return binary("*", &ir.Expr{Kind: ir.ExprNumber, Value: "-1"}, inner), nil
	case t.kind == tokPunct && t.text == "(":
		p.next()
		e, err := p.expr()
		if err != nil {
			return nil, err
		}
		if !p.isPunct(")") {
			return nil, fmt.Errorf("formula %q: missing ) at position %d", p.src, p.peek().pos)
		}
		p.next()
		return e, nil
	case t.kind == tokString:
		p.next()
		return &ir.Expr{Kind: ir.ExprString, Value: t.text}, nil
	case t.kind == tokIdent:
		p.next()
		if p.isPunct("(") {
			return p.call(t)
		}
		q, ok := p.queries[t.text]
		if !ok {
			return nil, fmt.Errorf("formula %q: %q is not a query of this panel", p.src, t.text)
		}
		if q == nil {
			return nil, fmt.Errorf("formula %q: query %q did not parse", p.src, t.text)
		}
		c := *q
		return &c, nil
	}
	return nil, fmt.Errorf("formula %q: unexpected %q at position %d", p.src, t.text, t.pos)
}

func (p *formulaParser) call(name token) (*ir.Expr, error) {
	if !ddFunctions[name.text] {
		return nil, fmt.Errorf("formula %q: unknown function %q", p.src, name.text)
	}
	p.next() // (
	var args []ir.Expr
	for !p.isPunct(")") {
		a, err := p.expr()
		if err != nil {
			return nil, err
		}
		args = append(args, *a)
		if p.isPunct(",") {
			p.next()
			continue
		}
		if !p.isPunct(")") {
			return nil, fmt.Errorf("formula %q: expected , or ) at position %d", p.src, p.peek().pos)
		}
	}
	p.next() // )
	if len(args) == 0 {
		return nil, fmt.Errorf("formula %q: %s() needs arguments", p.src, name.text)
	}
	return &ir.Expr{Kind: ir.ExprFunc, Name: name.text, Args: args}, nil
}
