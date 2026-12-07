# 0001. Canonical intermediate representation

Status: accepted, 2026-12-02

## Context

The kit must read assets from several vendors and write several open formats. Direct vendor-to-format converters grow as sources times targets and cannot share grading or validation.

## Decision

All readers emit, and all writers consume, a single model in `internal/ir`: assets, queries with an optional syntax tree, fidelity grade, notes, and the untouched raw source. The IR carries a schema version (`opsmk.dev/ir/v1alpha1`) and will be published as a JSON Schema.

## Consequences

- Adding a source or a target is one component.
- Grading and "never translate silently" are enforced once, in the IR.
- Anything a target cannot express must be said in a note; the IR does not hide loss.
- The IR is an API: breaking changes need a new schema version and a migration note.
