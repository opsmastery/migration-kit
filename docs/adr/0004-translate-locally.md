# 0004. Translate where the credentials are

Status: accepted, 2026-12-02

## Context

Dashboards and monitors contain internal service names, tags and hostnames, which is more sensitive than counts or signal names.

## Decision

Extraction and translation run in the CLI, or in a customer-side agent when a hosted service exists. Raw vendor JSON stays in the customer's network. What leaves is the IR with grades and notes, and only if the customer opts in.

## Consequences

- A hosted service stores grades, notes and parity results, not raw definitions, unless asked.
- Hosted translation, if ever offered, is a separate, explicit mode with its own data agreement.
- Reports embed no credentials and no raw vendor payloads.
