# Development plan (open-source track)

Technical milestones for `opsmk`. Each task carries a tier for how much review it needs: A (design first, careful review), B (standard), C (mechanical). Design decisions are in [adr/](adr/).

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
| Branching Collector config (ADR 0003) with persistent queues | A | failure-injection test: blackhole one branch, other keeps receiving (done: `lab/scripts/failure-injection.sh`; each backend stopped in turn, the other keeps its rate, the outage is replayed from the file-storage queue) |

## M1: Extract and translate Datadog monitors (week 3 to 5)

Status 2026-12-11: **done and merged** (#11, #12). `make ci` passes.

| Task | Tier | Gate | Status |
|---|---|---|---|
| Datadog reader: monitors, read-only, pagination, rate limits | B | recorded-fixture tests | Done. Corrected to the documented API shapes (monitor list is a bare array with integer ids; SLOs under `data`); 429 retried after `X-RateLimit-Reset`; `DD_SITE` supported |
| Datadog query parser to syntax tree (metric, scope, aggregators, functions, formulas) | A | parses the corpus, rejects unknown syntax loudly | Done (PR #5) |
| PromQL writer from the tree, with grades | A | conformance corpus: expected rule per monitor | Done (PR #6); now also returns each asset's expression |
| Metric-name mapping pack format and first pack | B | pack round-trips; unknown names flagged | Done: format, loader, `Unmapped`, Datadog host pack (28 entries) |
| Fixture generation (synthetic monitors, 200+) | C | corpus validates against IR | Done: 240 monitors in `testdata/datadog/`, read through the paging reader into a snapshot that validates |
| Table-driven tests per function mapping | C | coverage of every mapped function | Done: one case per mapping-table entry, plus a test that fails when a mapping has no case |
| Report writer: fidelity table with notes | B | golden-file test | Done: JSON, offline HTML and pull-request Markdown, golden files for each |
| `opsmk translate`: snapshot to rules and reports (added) | B | runs on the corpus; same input, same bytes | Done: rules, fidelity report and unmapped-metrics list; built-in packs embedded |

**Demo:** `make build && bin/opsmk translate -i testdata/datadog/snapshot.json -o /tmp/opsmk-out`. On the synthetic corpus: 240 monitors, 216 approximate, 24 manual (90% automatic), 0 exact (exact needs fixture evaluation, M3). The counts are pinned in `conformance/datadog_corpus_test.go`.

**Live check (2026-12-09), a lab Datadog account:** the integration tests pass, and `extract` then `translate` worked end to end on 7 monitors: 6 approximate, 1 manual (86% automatic). The account has no dashboards or SLOs, so those reader paths are still untested live. The run found one bug, now fixed with a conformance case: monitor names with template variables (`{{host.name}}`) made the rule file invalid.

**Live check (2026-12-10), the lab account seeded with `ddseed apply --count 150`:** Datadog accepted 133 of the 150 assets. `extract` read 140 (the 133 plus 7 older monitors). `translate` graded 123 approximate and 17 manual (88% automatic). The 113 rules pass `promtool check rules`, the 26 Perses dashboards pass `percli lint`, the 15 SLO files pass `oslo validate`, and `opsmk check` is OK. Datadog rejected 17 assets:
- 4 monitors need products the lab account lacks (logs, RUM).
- 3 estate dashboards have widgets missing fields Datadog now requires (slo, funnel, topology map, geomap).
- 10 monitors have queries Datadog rejects, 8 of them from `internal/synth`: `last(...)` as a time aggregator, `.as_count()` without `sum`, a forecast without a `next_` window, a service check whose threshold exceeds its check count; 2 estate monitors use audit and trace-analytics queries this account refuses. The synthetic corpus therefore holds shapes no real account can contain; the RC checklist has the fix as an item.

### Carried forward from M1

These do not block the M1 gate, but each one limits real-world results:

| Item | Tier | Why it matters |
|---|---|---|
| Writer applies mapping transforms: scale (thresholds), `where` splits, label renames, type changes | A, design first | Done ([design](design/mapping-transforms.md)): name, `where` matchers, renames, counter reads (`read: rate` for per-second gauges), `fold` and scale (values kept in the vendor's unit). Every host-pack entry is applied. Distributions to histograms: done ([design](design/distributions.md)), no shipped entry yet (the unit of Datadog's latency distribution is not in a source) |
| Query-aware "simple": ignore a rename when the query doesn't use that tag | A | Superseded: the writer applies renames, so unused ones no longer block an entry |
| Negated tag filters (`{!env:dev}`) in the parser | A | Done: negated filters become `!=` or `!~` matchers (`TAG_EXCLUDED`), and wildcard values become anchored regexes (`TAG_WILDCARD`) |
| Keyword arguments (`interval="60m"`) and `next_*` windows in the parser | A | Done: both parse; the writer grades them manual with `KEYWORD_ARGUMENT` or `FORECAST_WINDOW` |
| More mapping packs: APM `trace.*` to span metrics, common integrations | B | Done for what sources confirm: `datadog-apm` (hits and errors of HTTP server spans to spanmetrics calls) and `datadog-integrations` (Redis memory, PostgreSQL connections, JVM heap). Unmapped in the corpus: custom `shop.*` metrics, `system.disk.in_use` (Datadog's docs say both percent and fraction), `nginx.net.request` (not a real Datadog metric) and the legacy `trace.*.duration` gauge |
| `promtool check rules` on generated rules in CI | C | Done: the `promtool` CI job runs `make promtool-check` and `make promtool-test` with promtool 3.16.0 (matching the module in `go.mod`), downloaded and checksum-verified by `scripts/install-promtool.sh` |
| Record the pack format's `sources:` list (the original brief said `source:`) | C | Keep `mappings/README.md` and the brief consistent |
| Counter range independent of `--step`, with a scrape-interval option | A | Done ([design](design/counter-range.md)): `--sample-interval` (default 1m); counter and difference reads cover at least 4 samples (`COUNTER_RANGE_WIDENED`). Found by fixture evaluation: `rate()`/`increase()` use a range of one step (1m), which holds a single sample at a 60s scrape or export interval (the OTel SDK default), so counter rules return nothing. Today the workaround is `--step 4m`, which also coarsens the subquery step |
| Prune follows dependencies: keep a monitor that a kept SLO (`monitor_ids`) or dashboard widget (`alert_id`) uses | A, design first | Done ([design](design/prune-dependencies.md)): the reader records `dependsOn` (monitor SLOs, composite members, alert and SLO widgets) and prune keeps what kept assets use, with a note |
| Earn `exact` for proven shapes | A | Decided in [ADR 0009](adr/0009-when-exact.md) (accepted 2026-12-12): no translated query is exact, because Datadog rolls up before it aggregates and the target resamples; `exact` stays for assets with no query semantics, and parity is the proof for queries |

## M2: Dashboards and assess (week 6 to 7)

| Task | Tier | Gate |
|---|---|---|
| Datadog dashboard reader | B | fixtures (done: 45-dashboard corpus, golden snapshot) |
| Perses writer (verify Go SDK path first) | A | output validates with `percli lint` (done: `make dashboards-lint`, 45 dashboards, pinned plugin schemas; written without the Go SDK, which needs new modules) |
| Grafana writer (hub format) | B | imports into the lab Grafana (done: `scripts/grafana-import.sh`, 45 of 45; all 158 panel queries accepted by the lab Prometheus) |
| `opsmk assess` report (counts, grades, effort estimate) | B | runs on synthetic estate in under 1 minute (done: 285 assets in 0.6 s) |
| Template-variable and unit mapping | B | corpus cases (done) |

Design: [design/dashboards.md](design/dashboards.md). Status 2026-12-09: all gates met.

## M3: Parity engine (week 8 to 10)

| Task | Tier | Gate |
|---|---|---|
| Ingest parity, Step 0: canaries, counters, top-N series diff, rejection scan | A | detects injected loss in the lab (done: `lab/scripts/parity-gate.sh`; clean run passes, a 20% canary drop fails on canary, exporter counters and top-N) |
| Alert parity from firing histories (done) wired to Prometheus and vendor APIs | A | known-answer tests (done: `opsmk parity alerts`, Datadog v2 events and Prometheus range queries) |
| `promtool test rules` generator for unproven alerts | B | generated tests pass (done: `make promtool-test`; 276 of 288 corpus rules (translated with the shipped packs) get a test, all pass `promtool test rules`; the other 12 are skipped with a reason) |
| Panel parity (data comparison) | A | tolerance rules documented (done: `opsmk parity panels`, rules in design/parity.md) |
| `opsmk prune` with usage export | B | CSV and TVT inputs (both done; TVT's `tvt usage --source datadog` writes the CSV, see the [prune guide](guides/prune.md)) |

Design: [design/parity.md](design/parity.md). Status 2026-12-11: gates met, including the TVT input. The v2 events filter (`@monitor.id:<id>`) is not documented by Datadog; it was checked live on 2026-12-10; ingest checks run against two Prometheus-compatible backends (the lab). `--vendor datadog` (2026-12-12) counts the canary on Datadog, tested against a mocked API only; the top-N check stays unproven on Datadog, whose query API has no per-window series count.

## M4: Collector config and GitOps check (week 11 to 12)

| Task | Tier | Gate |
|---|---|---|
| `collector-config` generator for dual-write (delta conversion at vendor edge) | A | output passes `otelcol validate` (done: `make collector-validate`, 120 of 120 files across vendor × signals × temporality × load balancer, contrib 0.166.0) |
| `opsmk check` offline CI command for repo manifests | B | runs with no network (done: reads files only; tested with networking disabled) |
| GitHub Action wrapper | C | example workflow in `examples/` (done: `action.yml`, `examples/github-actions/migration-check.yml`; the `action` job in CI runs it on every change, from 2026-12-12) |

Design: [design/collector-config.md](design/collector-config.md). Status 2026-12-09: gates met.

## M5: New Relic and Dynatrace readers, SLOs, read-only MCP (week 13 to 18)

| Task | Tier | Gate |
|---|---|---|
| New Relic NRQL reader and parser | A | corpus |
| Dynatrace DQL/metric selector reader (mark OneAgent estates parity-limited) | A | corpus |
| SLO translation to OpenSLO | B | fixtures. Moved into the RC and done: OpenSLO v1, valid under `oslo validate` ([design](design/slo-openslo.md)). Still open: compiling to burn-rate rules (Sloth reads only v1alpha), and SLO parity |
| MCP server (ADR 0006), read-only tools | B | tool schema tests |

## M6: Hardening and 1.0 (week 19 to 22)

Security review (A), docs and guides (B, with C for examples), signed releases, Homebrew tap, container image, name and trademark re-check.

## M7: Control-plane hooks (later)

`serve` mode and the agent protocol from ADR 0004.

## Release candidate (RC) checklist

The RC is the MVP: Datadog monitors and dashboards to Prometheus rules and Perses, with grades, pruning and alert parity, tested on the lab. Status 2026-12-11.

**M1: monitors**
- [x] `opsmk extract` for Datadog, read-only, matching the documented API
- [x] `opsmk translate` for monitors, with fidelity report and unmapped-metric list
- [x] Synthetic corpus (240 monitors) and function-mapping coverage
- [x] Live check against a lab Datadog account (monitors only; it has no dashboards or SLOs)
- [x] Prototype estate imported (`testdata/datadog/estate`) and lab seeder built (`lab/ddseed`)
- [x] Seed the lab account (150 assets; 133 accepted) and rerun the live check, including dashboards and SLOs (see "Live check (2026-12-10)")
- [x] Make `internal/synth` generate only queries Datadog accepts (2026-12-10): no `last` time aggregator, `sum` over `.as_count()`, a forecast over `next_1d`, service-check thresholds within their check count, anomaly thresholds between 0 and 1. Datadog's monitor validate endpoint accepts 270 of the 280 generated monitors in a 400-asset plan; the 10 others need logs, APM facets, or real composite members. Grades did not change (216 approximate, 24 manual), so no pinned count moved. The lab account now holds 140 of the 150 seeded assets.
- [x] Writer applies mapping transforms (see "Carried forward from M1")
- [x] Merge `feature/mapping-pack` and `feature/m1-complete` (#11 and #12; #13, M3, also merged)
- [x] `promtool check rules` in CI (and `promtool test rules` on the generated tests)

**M2: dashboards and assess**
- [x] Dashboard reader fetches each dashboard's widgets (the list endpoint has none)
- [x] Dashboard queries parsed and graded per widget
- [x] Perses writer, valid under `percli lint` (the default target)
- [x] Grafana writer, imported into the lab Grafana
- [x] Template-variable and unit mapping
- [x] `opsmk assess`
- [x] Decide the default dashboard target: Perses or Grafana JSON as the default target. Perses ([ADR 0008](adr/0008-perses-default.md)); `--dashboards grafana|both` for Grafana

**M3: prune and parity**
- [x] `opsmk prune` CLI over the existing usage logic, CSV input (retired assets are reported by translate, not translated)
- [x] TVT input for prune (2026-12-10): `tvt usage --source datadog` writes the `kind,id,last_used,source` CSV, monitors from state changes (TVT #225) and dashboards and SLOs from Audit Trail views (TVT #226); [prune guide](guides/prune.md)
- [x] Ingest parity step 0: canaries, counters, top-N series diff, rejection scan (lab gate passes)
- [x] `opsmk parity alerts`: vendor firing history and Prometheus range queries into the existing comparison, with a text, JSON and HTML parity report (`--html`, 2026-12-11)
- [x] Check the Datadog v2 events filter `@monitor.id:<id>` against the live account (2026-12-10). A probe monitor fed a test metric fired and recovered; `@monitor.id` returned exactly its two alert events (nested `status` error then ok, `monitor_id`, RFC 3339 timestamp) and none of the account's 107 monitor audit events. The check found that a simple monitor's group comes back as `*`, which `opsmk parity alerts` mismatched; fixed in its own PR.
- [x] `opsmk parity panels`
- [x] `promtool test rules` cases for alerts that never fired

**M4: collector config and CI check**
- [x] `opsmk collector-config`, valid under `otelcol validate`
- [x] `opsmk check` and the GitHub Action, with an example workflow
- [x] Fixture evaluation in the conformance suite, so `exact` can be earned ([design](design/fixture-evaluation.md)): 7 cases carry fixtures with hand-derived Datadog results; the writer does not emit `exact` yet

**Other MVP criteria**
- [x] SLOs to OpenSLO: in the RC (decided 2026-12-09). Metric SLOs to OpenSLO v1, one file per time window, checked with `oslo validate` in CI ([design](design/slo-openslo.md)); monitor and time-slice SLOs are manual
- [x] M0 failure-injection test for the branching Collector (`lab/scripts/failure-injection.sh`)
- [x] Lab gate: 70% of the lab estate exact or approximate (met 2026-12-10: 88% on the seeded lab account, 123 approximate and 17 manual of 140)
- [x] The RC is lab-validated (decided 2026-12-11): tested on the lab account, 88% exact or approximate. A run on one real estate is the gate for 1.0, not for the RC.

**Release hardening (from M6)**
- [x] Security review of the reader, the CLI file handling and report escaping (2026-12-10; [findings and fixes](security-review.md))
- [x] Release workflow (`.github/workflows/release.yml`): a `v*` tag builds a draft release signed with keyless cosign, with SBOMs; a pull request that changes the release setup builds a snapshot
- [x] First tagged release: v0.1.0-rc.1 (2026-12-11), lab-validated, signed with keyless cosign and verified, published as a pre-release
- [x] Second published release candidate: v0.1.0-rc.3 (2026-12-18): prune dependencies, APM and integration packs, distributions to histograms, proxy flags, Datadog canary, mockdd, ADR 0009
  - `v0.1.0-rc.2` was tagged on 2026-12-18 and its release run failed at signing (cosign 3 needs `--bundle`). Fixed in OMK-REL-3. The rc.2 tag was removed and never had a release.
- [x] Guides in `docs/guides`, README quickstart, name and trademark re-check (2026-12-10: `opsmk` is free in the package registries checked; the trademark notes are kept outside this repo)

## Development log

| Date | Entry |
|---|---|
| 2026-12-11 | RC review. Read the repository for files that do not belong (no business content, secrets or personal paths in tracked files; `make guard` clean), ran `go test -race ./...`, `go vet`, `golangci-lint` and `go mod verify` (all clean), and read the CI and release workflows. Changes: workflow actions pinned to commit SHAs, `.github/CODEOWNERS` added, stale plan statuses corrected. Spec synced from the doc; the RC is lab-validated. Decided to publish with the existing history; the PR #5 description was cleaned. |
| 2026-12-11 | govulncheck before tagging: three standard-library advisories reachable from the code (GO-2026-7049, 7051, 7052), fixed by raising `go` in `go.mod` to 1.26.12. gitleaks over the full history: one hit, a false positive (a Prometheus strategy name in a help string). |
| 2026-12-11 | Repository made public. `v0.1.0-rc.1` tagged on `b7165f7` and published as a pre-release: four archives and SBOMs, checksums and the cosign signature verified against the release workflow identity. Ruleset on main: pull request, one code-owner approval, CI required, no force-push or deletion. |
| 2026-12-12 | Deep review before the next RC: hand-read parity, grading, prune, `check` and the Action; fuzzed the query parser and PromQL writer (about 12 million inputs over three runs); checked every CLI flag against the docs and translate output for byte-identical reruns. Fixed in #41: alert firings paired to match as many as possible (nearest-first pairing could report a false fail), a crash on a tag value Prometheus refuses as a matcher, colliding group keys, and `dev` as the version of `go install` builds. This change: govulncheck, gitleaks and the Action itself run in CI, the Action pins `setup-go` by SHA, unbuilt commands are hidden, docs updated. Open: prune dependencies (above). |
| 2026-12-18 | CI moved to a local runner (`scripts/ci.sh`, pre-push hook). `v0.1.0-rc.2` tagged, release run failed at signing; signing switched to one Sigstore bundle (OMK-REL-3) and the rc.2 tag removed. `v0.1.0-rc.3` tagged on `374e48e` and published as a pre-release: four archives and SBOMs, checksums and the cosign bundle verified against the release workflow identity. |

## Working agreements

- One package per pull request where possible.
- Tier A tasks start with a short written design in the PR description.
- Every translator change adds or updates a corpus case. No corpus case, no merge.
- Anything non-exact carries a note. `ValidateGraded` enforces it.
