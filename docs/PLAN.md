# Development plan (open-source track)

Technical milestones for `opsmk`. Each task carries an LLM tier (A, B, C) as defined in [AI-DEVELOPMENT.md](AI-DEVELOPMENT.md). The product Spec is [SPEC.md](SPEC.md); design decisions are in [adr/](adr/).

Rule for every milestone: it ends with a demo and a gate that a script can check. No milestone is "done" on opinion.

## Tier key

| Tier | Who | Use for |
|---|---|---|
| A | Frontier Claude | Design, IR changes, query-language parsing, parity semantics, security, anything that crosses packages |
| B | Claude Sonnet/Haiku, or a large local coder model (30B+) | Well-specified single-package work with tests, docs, refactors |
| C | Small local model (7B to 14B) | Mechanical, verifiable work: fixtures, table-driven tests, boilerplate, commit text |

## M0: Foundations (week 1 to 2)

| Task | Tier | Gate |
|---|---|---|
| `go mod tidy`, CI green on Linux and macOS | C | `make ci` passes |
| Scaffold complete: IR, grade, prune, firing comparison | done | unit tests pass |
| Lab compose stack: OTel demo, gateway Collector, open backend | B | `docker compose up` shows data in Grafana |
| Branching Collector config (ADR 0003) with persistent queues | A | failure-injection test: blackhole one branch, other keeps receiving |
| Spec sync script and hash check in CI | done | `make spec-check` passes |

## M1: Extract and translate Datadog monitors (week 3 to 5)

| Task | Tier | Gate |
|---|---|---|
| Datadog reader: monitors, read-only, pagination, rate limits | B | recorded-fixture tests |
| Datadog query parser to syntax tree (metric, scope, aggregators, functions, formulas) | A | parses the corpus, rejects unknown syntax loudly |
| PromQL writer from the tree, with grades | A | conformance corpus: expected rule per monitor |
| Metric-name mapping pack format and first pack | B | pack round-trips; unknown names flagged |
| Fixture generation (synthetic monitors, 200+) | C | corpus validates against IR |
| Table-driven tests per function mapping | C | coverage of every mapped function |
| Report writer: fidelity table with notes | B | golden-file test |

## M2: Dashboards and assess (week 6 to 7)

| Task | Tier | Gate |
|---|---|---|
| Datadog dashboard reader | B | fixtures |
| Perses writer (verify Go SDK path first) | A | output validates with `percli lint` |
| Grafana writer (hub format) | B | imports into the lab Grafana |
| `opsmk assess` report (counts, grades, effort estimate) | B | runs on synthetic estate in under 1 minute |
| Template-variable and unit mapping | B | corpus cases |

## M3: Parity engine (week 8 to 10)

| Task | Tier | Gate |
|---|---|---|
| Ingest parity, Step 0: canaries, counters, top-N series diff, rejection scan | A | detects injected loss in the lab |
| Alert parity from firing histories (done) wired to Prometheus and vendor APIs | A | known-answer tests |
| `promtool test rules` generator for unproven alerts | B | generated tests pass |
| Panel parity (data comparison) | A | tolerance rules documented |
| `opsmk prune` with usage export | B | CSV and TVT inputs |

## M4: Collector config and GitOps check (week 11 to 12)

| Task | Tier | Gate |
|---|---|---|
| `collector-config` generator for dual-write (delta conversion at vendor edge) | A | output passes `otelcol validate` |
| `opsmk check` offline CI command for repo manifests | B | runs with no network |
| GitHub Action wrapper | C | example workflow in `examples/` |

## M5: New Relic and Dynatrace readers, SLOs, read-only MCP (week 13 to 18)

| Task | Tier | Gate |
|---|---|---|
| New Relic NRQL reader and parser | A | corpus |
| Dynatrace DQL/metric selector reader (mark OneAgent estates parity-limited) | A | corpus |
| SLO translation to Sloth or OpenSLO | B | fixtures |
| MCP server (ADR 0006), read-only tools | B | tool schema tests |

## M6: Hardening and 1.0 (week 19 to 22)

Security review (A), docs and guides (B, with C for examples), signed releases, Homebrew tap, container image, name and trademark re-check.

## M7: Control-plane hooks (later)

`serve` mode and the agent protocol from ADR 0004. Product work for the hosted side lives outside this repository.

## Working agreements

- One package per pull request where possible.
- Tier A tasks start with a short written design in the PR description.
- Every translator change adds or updates a corpus case. No corpus case, no merge.
- Anything non-exact carries a note. `ValidateGraded` enforces it.
