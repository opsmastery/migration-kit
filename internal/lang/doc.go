// Package lang holds the hand-written query parsers (datadogq, nrql, dql,
// spl, signalflow). Each builds an ir.Expr syntax tree that can be checked
// and graded; none rewrites strings with regular expressions. PromQL and
// LogQL come from the upstream parsers. Milestones M1, M5, M6.
//
// datadogq (M1) parses a subset of Datadog metric queries; the others are
// not implemented yet. See docs/PLAN.md.
//
// Dynatrace is the exception to "hand-written": ReadDQL and
// ReadDynatraceSelector list what a query reads through Telemetry Value
// Tracker's extractors, so the two tools read a query the same way. They
// return names (ir.Reads), not a syntax tree.
package lang
