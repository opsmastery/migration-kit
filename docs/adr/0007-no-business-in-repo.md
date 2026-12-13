# 0007. No business content in this repository

Status: accepted, 2026-12-02

## Context

The project is open source. Business context (pricing, prospects, partner terms, go-to-market) must never be published with it.

## Decision

Business material lives outside the repository, in the tool folder's `business/` directory. The product spec is kept outside the repository too (amended 2026-12-12); the repository holds the technical plan, architecture and decisions. CI runs `scripts/no-business-guard.sh` and fails on business-looking terms.

## Consequences

- Genuinely technical uses of a flagged word go in `.business-guard-allow` with a reason.
- The guard is a safety net, not a substitute for review.
