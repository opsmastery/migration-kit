# 0002. Names: repository `migration-kit`, binary `opsmk`

Status: accepted, 2026-12-02

## Context

The working name `omk` collides with other tools named `omk` (a Rust CLI crate and an npm package among them). `omigrate` is taken by a database-migration tool. `opsmk` was free on npm, PyPI, crates.io and apt, and GitHub had no repository of that name, when checked on 2026-12-02. Homebrew, the AUR, Docker Hub and pkg.go.dev were not checked.

## Decision

- Repository: `github.com/opsmastery/migration-kit`
- Go module: `github.com/opsmastery/migration-kit`
- Binary and command: `opsmk`
- The product is still called the Observability Migration Kit.

## Consequences

- Re-check Homebrew, the AUR, Docker Hub and pkg.go.dev before the first release.
- Brand assets still carry the old `omk` abbreviation; renaming them is a separate decision.
