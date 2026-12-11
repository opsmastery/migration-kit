// Package report renders the reports a reviewer reads: today the fidelity
// report (coverage plus one row per asset, with its grade and every note) and
// the alert parity report (one row per rule, with its old and new firings).
//
// Reports are static files that work offline and air-gapped: JSON for tools,
// self-contained HTML for people (no scripts, no external assets), and
// Markdown for a pull-request description. Output is deterministic for a given
// input, so reports can be committed and diffed. Nothing here reads the clock;
// the caller passes the generation time.
//
// The report never hides anything: an ungraded asset is an error, a
// non-exact asset without a note is an error (ir.ValidateGraded), and rows are
// ordered so the assets that need a human come first.
package report
