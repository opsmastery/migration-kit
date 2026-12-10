package lang

import (
	"strings"
	"testing"

	"github.com/opsmastery/migration-kit/internal/ir"
)

func TestParseDatadogFormula(t *testing.T) {
	a, _ := ParseDatadogQuery("sum:errors{*}.as_count()")
	b, _ := ParseDatadogQuery("sum:hits{*}.as_count()")
	qs := map[string]*ir.Expr{"a": a, "b": b, "bad": nil}

	ok := []struct{ formula, want string }{
		{"a", "func"}, // .as_count() wraps the aggregate
		{"100 * a / b", "binary"},
		{"(a - b) / a", "binary"},
		{"abs(a)", "func"},
		{"-a", "binary"},
		{"a * -1", "binary"},
		{"clamp_max(a / b, 1)", "func"},
	}
	for _, c := range ok {
		e, err := ParseDatadogFormula(c.formula, qs)
		if err != nil {
			t.Errorf("%q: %v", c.formula, err)
			continue
		}
		if string(e.Kind) != c.want {
			t.Errorf("%q: top node %s, want %s", c.formula, e.Kind, c.want)
		}
	}
	// Precedence: 100 * a / b is (100 * a) / b.
	e, _ := ParseDatadogFormula("100 * a / b", qs)
	if e.Name != "/" || e.Args[0].Name != "*" {
		t.Errorf("precedence: %+v", e)
	}
	// The leaf is a copy of the query tree, not a shared pointer.
	e, _ = ParseDatadogFormula("a", qs)
	e.Name = "changed"
	if a.Name == "changed" {
		t.Error("formula leaf aliases the query tree")
	}

	bad := map[string]string{
		"":            "empty",
		"c + a":       "not a query",
		"bad + a":     "did not parse",
		"frob(a)":     "unknown function",
		"(a + b":      "missing )",
		"a +":         "unexpected",
		"a b":         "unexpected",
		"abs()":       "needs arguments",
		"a{env:prod}": "tag block",
	}
	for f, want := range bad {
		if _, err := ParseDatadogFormula(f, qs); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", f, err, want)
		}
	}
}
