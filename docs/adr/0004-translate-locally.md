# 0004. Translate where the credentials are

Status: accepted, 2026-12-02; amended 2026-12-12

## Context

Dashboards and monitors contain internal service names, tags and hostnames, which is more sensitive than counts or signal names.

## Decision

Extraction and translation run in the CLI, on a machine that holds the credentials. Raw vendor JSON stays in the user's network. opsmk sends nothing anywhere except the read-only vendor API calls and the parity queries the user points it at.

## Consequences

- Snapshots, reports and the IR are local files. Where they go next is the user's choice.
- Any future mode that sends data off the machine (`opsmk serve`, ADR 0004's agent protocol) is opt-in and documented before it ships.
- Reports embed no credentials and no raw vendor payloads.
