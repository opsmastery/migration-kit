// Package lang holds the hand-written query parsers (datadogq, nrql, dql,
// spl, signalflow). Each builds an ir.Expr syntax tree that can be checked
// and graded; none rewrites strings with regular expressions. PromQL and
// LogQL come from the upstream parsers. Milestones M1, M5, M6.
//
// Not implemented yet; see docs/PLAN.md.
package lang
