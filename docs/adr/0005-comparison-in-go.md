# 0005. Parity comparison in pure Go; DuckDB optional

Status: accepted, 2026-12-02. Supersedes the "DuckDB for comparison" line in the first spec draft.

## Context

The first draft proposed DuckDB for interval and series comparison. The Go DuckDB driver needs cgo, which breaks a static `CGO_ENABLED=0` release and complicates cross-compiling for macOS and Linux on both architectures.

## Decision

Implement comparison in pure Go: a 14-day window at one-minute resolution is about 20,000 points per series, which fits in memory for the series a parity run compares. Offer DuckDB later behind a build tag for very large windows, as a separate artifact.

## Consequences

- The default binary stays static and easy to install.
- Very large estates may need the tagged build; measure before building it.
- The comparison code is plain Go, so unit tests need no database.
