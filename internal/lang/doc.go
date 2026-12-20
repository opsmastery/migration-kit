// Package lang holds the hand-written query parsers (datadogq, nrql, dql,
// spl, signalflow). Each builds an ir.Expr syntax tree that can be checked
// and graded; none rewrites strings with regular expressions. PromQL and
// LogQL come from the upstream parsers. Milestones M1, M5, M6.
//
// datadogq (M1) parses a subset of Datadog metric queries; the others are
// not implemented yet. See docs/limitations.md.
package lang
