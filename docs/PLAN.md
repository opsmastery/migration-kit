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
| Dynatrace DQL/metric selector reader (mark OneAgent estates parity-limited) | A | corpus. Broken into OMK-DT-1 to OMK-DT-6 below |
| SLO translation to OpenSLO | B | fixtures. Moved into the RC and done: OpenSLO v1, valid under `oslo validate` ([design](design/slo-openslo.md)). Still open: compiling to burn-rate rules (Sloth reads only v1alpha), and SLO parity |
| MCP server (ADR 0006), read-only tools | B | tool schema tests |

### M5 Dynatrace reader: tasks

Planned 2026-12-20. One pull request per task, in this order. Each task after the first builds on the one before it.

What the plan rests on:

- **Recorded answers, not the docs.** Telemetry Value Tracker (tvt) captured a Dynatrace SaaS trial tenant on 2026-12-19 and recorded what a read-only platform token gets in its [ADR 0015](https://github.com/opsmastery/tvt/blob/main/docs/adr/0015-dynatrace-on-a-platform-only-tenant.md). opsmk builds for that tier: platform APIs and a platform token.
- **Classic is not covered.** The tenant has no classic dashboards API (404), no objects in the metric events schema and no classic token. Classic dashboards, metric events, classic SLOs and Managed clusters are named gaps until a tenant that has them is captured. No code path for them ships untested.
- **The trial tenant is temporary.** Every fixture a task needs is captured before the code that reads it. All tests run from scrubbed fixtures: no tenant and no credentials in CI.
- **Read-only.** GET, and POST only to the Grail query path. No billed query (DQL on logs, spans or events) unless the task names it, with the scanned bytes recorded in the pull request.
- **One reading of a query across the suite.** tvt owns the metric selector and DQL extractors (`pkg/parse/dtselector`, `pkg/parse/dql`). opsmk imports them and does not fork them.

| ID | Task | Tier | Gate | Status |
|---|---|---|---|---|
| OMK-DT-1 | `internal/source/dynatrace`: read-only extract of Davis anomaly detectors, platform SLOs, and the tenant's own Dashboards and Notebooks into a snapshot, and `opsmk extract --source dynatrace` | A, design first | recorded-fixture tests; a request that is not GET fails the test; the snapshot validates; ids match the rows `tvt usage --source dynatrace` writes | Done: 4 assets from the recorded tenant answers, golden snapshot in `testdata/dynatrace`; every asset manual until OMK-DT-4. The scrubber check came with it, since this task adds the fixtures |
| OMK-DT-2 | `lab/mockdt`: a mock server on loopback for the endpoints OMK-DT-1 reads, serving the scrubbed fixtures | B | `opsmk extract --source dynatrace` against the mock gives the golden snapshot. The scrubber check (`TestFixturesAreScrubbed`, in `make ci`) fails on a token, an email outside `example.com` or a real environment ID | Done: `lab/mockdt`, and the snapshot read from it equals the golden one |
| OMK-DT-3 | Query reading: import tvt's extractors, record on each query what it reads (metric keys, tables, dimensions) and whether the reading is assumed | A | the import builds with `CGO_ENABLED=0`; every fixture query has a pinned reading; a query the extractor cannot read is marked assumed, never empty | Done. Both decisions settled on 2026-12-23: v0.1.0-rc.4 ships with tvt pinned to a commit of its main (no tvt release holds the extractors yet) and Go at 1.27.5 |
| OMK-DT-4 | Translation: metric selectors and simple DQL `timeseries` to PromQL, DQL log filters to LogQL, each graded exact, approximate or manual (needs a human) | A, design first | conformance corpus with one case per supported shape and one per refused shape; anything not understood is manual with a note, never guessed | Open |
| OMK-DT-5 | `opsmk assess` and parity for Dynatrace assets: OneAgent estates marked parity-limited, and Dashboard and Notebook use taken from the query log through the usage CSV | A | assess runs on the fixture snapshot; a parity run on an estate fed by OneAgent reports limited, not pass; an asset with no usage row is never retired | Done for what can be built before translation. Assess sizes a Dynatrace snapshot from its own grades, with ready-made documents counted apart and the classic tier named as not read. A panel query on `dt.*` or `builtin:*` keys is `limited`, every other one unproven, nothing passes. The `timeseries` results of the three seeded metrics are recorded (0 bytes scanned). The detector's firing history is recorded (one approved events query, 36,201 bytes scanned) and read into firings matched to the detector. Not done: panel parity against the tenant and the open side of alert parity, which both wait on OMK-DT-4. Alert parity is unproven until then, and `parity alerts` has no Dynatrace side |
| OMK-DT-6 | Docs: `docs/commands/`, `docs/limitations.md`, the README sources table, CHANGELOG | B | every flag and gap in the code is in the docs; `make ci` passes | Done for what is built (OMK-DT-1 to OMK-DT-3): each command page says what it does with a Dynatrace snapshot, and the limitations list the gaps. OMK-DT-4 and OMK-DT-5 update the docs their own changes touch |

**OMK-DT-1, the reader.**
- Endpoints, all recorded in ADR 0015: detectors from `/platform/classic/environment-api/v2/settings/objects` with schema `builtin:davis.anomaly-detectors` (the DQL is in `value.analyzer.input[]` under `query`); SLOs from `/platform/slo/v1/slos` (DQL in `customSli.indicator`); documents from `/platform/document/v1/documents`, then `/{id}/content` (a Dashboard holds DQL in `tiles.<n>.query`, a Notebook in `sections[].state.input.value`).
- Kinds and ids: a detector is a monitor, an SLO is an SLO, a Dashboard is a dashboard (`dynatrace-dashboard-<document id>`, the id tvt writes in the usage CSV). A Notebook has no IR kind of its own: it is read as a dashboard whose panels are its sections, with the id `dynatrace-notebook-<document id>`, so a future `notebook` usage row matches it and a `dashboard` row never does by accident.
- A ready-made document (one with an `originAppId`) is counted and not extracted: it belongs to a Dynatrace app, not to the customer. A document the token cannot read is an error that names it, never a silent skip.
- Same guards as the Datadog reader: https only, hosts under the Dynatrace domains or one the user names, no redirect followed, the token in the Authorization header only and cut out of every error, bounded pages.
- Credentials from the environment: `DT_ENVIRONMENT` and `DT_PLATFORM_TOKEN`, the names tvt uses.
- Fixtures: tvt's scrubbed captures of the same endpoints (`testdata/dynatrace/platform` in tvt), copied as they are. Nothing new is needed from the tenant.
- Not in this task: reading what a query means (OMK-DT-3), any grade (OMK-DT-4).

**OMK-DT-2, the mock.** As `lab/mockdd` does for Datadog: loopback only, https with a generated CA, GET only, the fixture folder as its estate. The scrubber check landed with OMK-DT-1: a test over the fixture folder with tvt's rules (no token shape, no JWT, no email outside `example.com`, no environment ID other than `abc12345`), run by `make ci` and before every commit that adds a fixture.

**OMK-DT-3, query reading.** Two things to settle in the pull request, both found while planning:
- tvt's extractors are in `github.com/opsmastery/tvt/pkg/parse/dtselector` and `pkg/parse/dql`, not in `pkg/collect/dynatrace`. They use the standard library only. They were merged on 2026-12-19, after tvt's latest tag (v0.1.2), so the import needs a tvt release that holds them, or a pseudo-version of tvt's main until there is one. tvt `v0.2.0-rc2` holds both packages, and the pin moved from the pseudo-version to that tag under OMK-REL-7 (2026-12-28). It moved to `v0.2.0-rc3` on 2026-12-30, the first tag with the syntax trees.
- tvt's `go.mod` asks for Go 1.27.3. Importing it raises opsmk's `go` line from 1.26.12 to at least that.

**OMK-DT-4, translation.** tvt's packages are reference extractors: they return the names a query reads (keys, dimensions, tables, fields), not its structure. Translation needs the structure: the aggregation, the filter conditions with their values, the interval, the arithmetic. This task therefore starts with a request to tvt, not with code here: tvt exports a syntax tree from the same parsers (for a selector: key, transformation chain and arguments; for DQL: commands, parameters and expressions). opsmk does not write a second parser. tvt exports the tree since `v0.2.0-rc3` (`dql.ParseTree`, `dtselector.ParseTree`, form `tvt.syntaxtree/v1`), and `go.mod` builds against that release, so the task is no longer blocked. The form is held by a contract test before any translation is written: `testdata/contract/tvt-syntaxtree/` is a copy of tvt's golden file, and `internal/lang/contract_test.go` checks that the tvt version in `go.mod` gives exactly those trees and that the file holds no node kind or field opsmk has not been taught. Translation itself is still open.
- In scope once unblocked: one metric key with `sum`, `avg`, `min`, `max` or `count`, `by:`, simple `filter:` equality, and arithmetic between such series (the SLO shape) to PromQL; `fetch logs` with `filter` on equality, `contains` and `matchesPhrase` to a LogQL selector and line filters; selectors with `splitBy`, `filter(eq/ne/in)`, an aggregation and `rate`.
- Grades follow [ADR 0009](adr/0009-when-exact.md): a translated query is approximate at best, and parity is the proof. Everything else is manual with a note that names what was not understood: `fieldsAdd` with array arithmetic beyond the SLO shape, `join`, `lookup`, `parse`, entity selectors, Davis analyzers other than the static threshold.
- Metric names: OTLP metrics keep their name in Grail, so the mapping is the OTel to Prometheus naming rule the Datadog writer already applies. `dt.*` built-in keys have no open equivalent unless a mapping pack gives one, and are listed as unmapped.
- Corpus: the four seeded queries (detector, SLO, two tiles, one notebook section) plus synthetic cases, marked as synthetic. The tenant holds no log tile and no metric selector, so those shapes are synthetic only and the limitation is stated.

**OMK-DT-5, assess and parity.**
- Assess: counts and grades per kind, ready-made documents counted apart, classic assets listed as not read.
- Parity-limited: metrics a OneAgent produces (`dt.*`, `builtin:*`) have no second writer in a dual-write setup, so parity cannot compare them. A check over those keys reports limited with the reason, never pass. The trial has no OneAgent host, so the rule is tested on key names, and that is stated.
- Use: a Dashboard's last view comes from the query log through `tvt usage --source dynatrace` and `opsmk prune --usage`. `last_used` is an upper bound. Detectors, SLOs and Notebooks get no row and are never retired.
- Fixtures to capture before any code: a `timeseries` result for the seeded metrics over a fixed window (metric queries scanned 0 bytes on Dec 19), for panel parity. Captured 2026-12-24: `testdata/dynatrace/platform/query_timeseries_*.json`, 0 bytes scanned. Alert parity needs the detector's firing history, which is a query on events and is billed: it is captured only if this task is approved to send it, at the smallest window, with the scanned bytes in the pull request. Without it, Dynatrace alert parity ships as unproven. Approved and captured 2026-12-24: `testdata/dynatrace/platform/query_davis_events_detector.json`, 36,201 bytes scanned. Alert parity is still unproven, for want of a translated rule.

**OMK-DT-6, docs.** Command pages for the new source, limitations (platform tier only, classic not covered, masked literals in the query log, OneAgent parity, synthetic-only shapes), the README sources and targets table, CHANGELOG. Each earlier task also updates the docs its own change touches.

**Vendor parity.** Dynatrace is already in tvt (source, usage export). This work is opsmk's side of the same vendor. Each pull request links tvt's matching pull requests.

## M6: Hardening and 1.0 (week 19 to 22)

Security review (A), docs and guides (B, with C for examples), signed releases, Homebrew tap, container image, name and trademark re-check.

## M7: Control-plane hooks (later)

`serve` mode and the agent protocol from ADR 0004.

## Later: IaC catalog, delivery and shadow cutover

Carried over from the roadmap of the archived `opsmastery/omk` repository (its OMK-11, OMK-13 and OMK-14), renumbered here so they don't collide with that repository's ids. Not scheduled. Each is tier A and starts with a short design.

| Task | What | Tier | Gate |
|---|---|---|---|
| OMK-IAC-1 | IaC catalog: read OpenTofu or Terraform state, plan JSON and HCL, and CloudFormation templates. Match each Datadog dashboard, monitor and SLO to its resource address, file and owners, and classify it as managed, click-ops, drifted or orphaned in code. Write `catalog.json` and a catalog section in `opsmk assess`. Read-only: never runs `plan` or `apply`, and keeps nothing from state beyond ids and the attributes it compares | A | a synthetic state, plan and HCL corpus gives the expected class for every asset; no state value other than ids and compared attributes reaches the output |
| OMK-IAC-2 | `opsmk deliver`: write IaC-native output (OpenTofu or Terraform Grafana provider, Grafana file provisioning, Git Sync, Perses as code, Prometheus rule files or `PrometheusRule` resources) into the repository the catalog names, as a draft pull request with that repository's reviewers. Stable ids derived from the vendor ids, so a re-run updates instead of duplicating. Validation (`promtool`, `percli lint`, dashboard schema, data source UIDs) before the pull request | A | two runs on the same snapshot give the same files; a failing validation opens no pull request |
| OMK-IAC-3 | Shadow mode and cutover: deliver into a labeled, read-only migration folder with alerts on a test contact point until `opsmk parity alerts` passes. Cutover is a separate pull request that moves contact points and folders, and the vendor's assets are retired last | A | no cutover pull request is opened while any delivered alert is unproven or failing |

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
- [x] Third release candidate: v0.1.0-rc.4 (2026-12-23): Dynatrace extract, query reading and prune, Datadog log monitors to LogQL rules, trace-analytics monitors to TraceQL notes, log and span widgets to Loki and Tempo panels in Grafana, signed dry run of the release workflow
- [x] Guides in `docs/guides`, README quickstart, name and trademark re-check (2026-12-10: `opsmk` is free in the package registries checked; the trademark notes are kept outside this repo)

## Development log

| Date | Entry |
|---|---|
| 2026-12-11 | RC review. Read the repository for files that do not belong (no business content, secrets or personal paths in tracked files; `make guard` clean), ran `go test -race ./...`, `go vet`, `golangci-lint` and `go mod verify` (all clean), and read the CI and release workflows. Changes: workflow actions pinned to commit SHAs, `.github/CODEOWNERS` added, stale plan statuses corrected. Spec synced from the doc; the RC is lab-validated. Decided to publish with the existing history; the PR #5 description was cleaned. |
| 2026-12-11 | govulncheck before tagging: three standard-library advisories reachable from the code (GO-2026-7049, 7051, 7052), fixed by raising `go` in `go.mod` to 1.26.12. gitleaks over the full history: one hit, a false positive (a Prometheus strategy name in a help string). |
| 2026-12-11 | Repository made public. `v0.1.0-rc.1` tagged on `b7165f7` and published as a pre-release: four archives and SBOMs, checksums and the cosign signature verified against the release workflow identity. Ruleset on main: pull request, one code-owner approval, CI required, no force-push or deletion. |
| 2026-12-12 | Deep review before the next RC: hand-read parity, grading, prune, `check` and the Action; fuzzed the query parser and PromQL writer (about 12 million inputs over three runs); checked every CLI flag against the docs and translate output for byte-identical reruns. Fixed in #41: alert firings paired to match as many as possible (nearest-first pairing could report a false fail), a crash on a tag value Prometheus refuses as a matcher, colliding group keys, and `dev` as the version of `go install` builds. This change: govulncheck, gitleaks and the Action itself run in CI, the Action pins `setup-go` by SHA, unbuilt commands are hidden, docs updated. Open: prune dependencies (above). |
| 2026-12-18 | CI moved to a local runner (`scripts/ci.sh`, pre-push hook). `v0.1.0-rc.2` tagged, release run failed at signing; signing switched to one Sigstore bundle (OMK-REL-3) and the rc.2 tag removed. `v0.1.0-rc.3` tagged on `374e48e` and published as a pre-release: four archives and SBOMs, checksums and the cosign bundle verified against the release workflow identity. |
| 2026-12-20 | Dynatrace reader planned as OMK-DT-1 to OMK-DT-6 (M5), on what tvt's ADR 0015 recorded from a platform-only trial tenant. Found while planning: tvt's query extractors live in `pkg/parse/dtselector` and `pkg/parse/dql`, are newer than tvt's latest tag, and return names, not a syntax tree, so translation (OMK-DT-4) waits on an export from tvt. |
| 2026-12-23 | Dynatrace usage rows in `prune` (#66), Dynatrace docs (OMK-DT-6), Datadog log and trace-analytics monitors (OMK-LOGQL-1) and log and span widgets (OMK-LOGQL-2) merged. The release workflow gained a signed snapshot dry run on `workflow_dispatch` (OMK-REL-5); it passed on main: checksums, Sigstore bundle and the built binary all verified. Changelog section for `v0.1.0-rc.4` (OMK-REL-6). |
| 2026-12-24 | OMK-DT-5: `assess` runs on a Dynatrace snapshot, parity gained the `limited` status for OneAgent keys, and `parity panels` reports a Dynatrace snapshot offline. Three `timeseries` results captured from the trial tenant for panel parity: five read-only metric queries, 0 bytes scanned. The OneAgent rule is tested on key names only: the tenant has no OneAgent host. The billed events query for the detector's firing history was approved the same day and sent once: 36,201 bytes scanned, one firing recorded, with the series that caused it (0 bytes). Alert parity for Dynatrace stays unproven: there is no translated rule to compare the firing with. OMK-DT-4 is still blocked on a syntax tree from tvt. |
| 2026-12-28 | OMK-LOGQL-3: template variables in dashboard log and span searches, for Grafana. A whole-value variable (`$env`, `env:$env.value`, `env:$env`) becomes a regex match on `${env:regex}` in LogQL and TraceQL. A review of the first version found that Grafana's regex format writes `checkout.api` as `checkout\.api`, which Loki and Tempo refuse in a double-quoted string, so the variable is now written in a backtick string. The same review found the reader rewriting `$name` across the whole composed query text: it now resolves variables word by word in the search only, and anything else with a `$` is manual with the reason. Checked against the Grafana, Loki and Tempo sources and by a test that fills the variables in as Grafana does. Not checked in a running Grafana, Loki or Tempo. `env:$env` with no `.value` is read as the value, which Datadog's documentation does not cover. Design: [design/dashboard-log-span-panels.md](design/dashboard-log-span-panels.md). |
| 2026-12-28 | OMK-LOGQL-4: Loki log panels in Perses dashboards. Log widgets become `LokiTimeSeriesQuery` panels and `log_stream` widgets `LogsTable` panels with `LokiLogQuery`; span panels stay text. The panel translation moved into `internal/target/events`, shared by both writers. A review against the Perses v0.55.1 and Loki plugin 0.7.1 sources found three things. Perses applies a format to a variable's all value, so Grafana's `${env:regex}` would match nothing with All selected: a Perses query now holds `${env}`, which Perses fills in unescaped, and the note says what a value with a regex character does. The fixed one minute window of a time series misses logs when points are further apart and counts them twice when closer: the note now says so. The reader's `EVENT_QUERY` note still said that only Grafana translates a log query. Checked against the Perses sources and by a test that fills the variables in as Perses does. Not checked in a running Perses or Loki, and `percli lint` was not run again after the variable form changed. Design: [design/dashboard-log-span-panels.md](design/dashboard-log-span-panels.md). |
| 2026-12-28 | OMK-PARITY-2: a contract test for the usage CSV. `tvt usage` writes it and `prune --usage` reads it, and nothing checked the file between the two. tvt now keeps a golden file per vendor, written by its real command. `testdata/contract/tvt-usage/` holds a copy of each, `scripts/sync-tvt-contract.sh` makes the copies and records the tvt commit and the SHA-256 of each, and the tests run the real reader on them: every parsed row, the refusal of the other vendor's file, a copy edited by hand, and the whole command on the Dynatrace fixture snapshot. Checked by renaming a column in tvt on a scratch branch: tvt's test failed, and after a refresh the reader test here failed. The copies came from the tvt pull request's commit until it merged. On 2026-12-29 they were refreshed from tvt's main: the files are the same and the record now names the main commit. `go.mod` is not touched. |
| 2026-12-28 | OMK-REL-8: clean install check on `v0.1.0-rc.4`. The published archive, `checksums.txt` and its Sigstore bundle were downloaded and verified, then installed in a new container with no network and only those files mounted, for linux/arm64 and linux/amd64 (emulated). `opsmk --version`, `assess`, `translate` and `check` all passed on the sample snapshot (240 assets, 292 rules, 0 errors). One gap: the quick start told the reader to clone the repository, because the archive does not hold the sample snapshot. The quick start now downloads that one file from the tag, and the release guide runs the check before the tag on a local build and on the draft before it is published. macOS archives are not covered by a container. Proposed, not done: ship the sample snapshot in the archive, which changes the release build. |
| 2026-12-30 | A contract test for the syntax trees, ahead of OMK-DT-4. tvt `v0.2.0-rc3` is the first release with `dql.ParseTree` and `dtselector.ParseTree`, and `go.mod` moved to it from `v0.2.0-rc2`. `testdata/contract/tvt-syntaxtree/golden.json` is a copy of tvt's golden file (155 cases), made by `scripts/sync-tvt-contract.sh`, which now copies both contract sets and records the same tvt version for each. `internal/lang/contract_test.go` compares the copy with the parsers in the build and refuses a node kind or a field that is not listed there. No translation yet: OMK-DT-4 stays open, no longer blocked. |

## Working agreements

- One package per pull request where possible.
- Tier A tasks start with a short written design in the PR description.
- Every translator change adds or updates a corpus case. No corpus case, no merge.
- Anything non-exact carries a note. `ValidateGraded` enforces it.
