# 0007. No business content in this repository

Status: accepted, 2026-12-02

## Context

The project is open source. Business context (pricing, prospects, partner terms, go-to-market) must never be published with it.

## Decision

Business material lives outside the repository, in the tool folder's `business/` directory. The public Spec is generated only from the Spec tab of the source document, never the Business tab. CI runs `scripts/no-business-guard.sh` and fails on business-looking terms; `scripts/check-spec-hash.sh` fails if `docs/SPEC.md` is edited by hand.

## Consequences

- Genuinely technical uses of a flagged word go in `.business-guard-allow` with a reason.
- The guard is a safety net, not a substitute for review.
