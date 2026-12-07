# 0006. The MCP server is read-only

Status: accepted, 2026-12-02

## Context

Agents can use `opsmk` through the Model Context Protocol. Extraction must still use the vendors' REST APIs: MCP responses are sized for agent context, not bulk export.

## Decision

`opsmk mcp` exposes read-only tools: `assess`, `list_assets`, `get_translation`, `get_parity_report`, and `suggest_fix`. `suggest_fix` returns a labeled suggestion for a manual asset and writes nothing. Writes happen only as pull requests through the GitOps path, reviewed by a person. Write tools are absent from the default build. Every tool call is logged and no tool returns secrets.

## Consequences

- Vendor MCP servers are used for lookups during review, not for export.
- AI-suggested translations stay graded `manual` until parity passes.
