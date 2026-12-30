# Changelog

All notable changes are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Added

- A contract test for the syntax trees of Dynatrace queries, which Telemetry Value Tracker's parsers write and the translation in OMK-DT-4 will read. `testdata/contract/tvt-syntaxtree/` holds a copy of tvt's golden file: 155 DQL queries and metric selectors, each with its tree or its error, in the form `tvt.syntaxtree/v1`. `internal/lang/contract_test.go` checks that the copy is unedited, that it was taken from the tvt version in `go.mod`, that this version's parsers give exactly the trees in the copy, and that the copy holds no node kind or field opsmk does not list. Nothing is translated yet.
- A contract test for the usage CSV that `tvt usage` writes and `opsmk prune --usage` reads (OMK-PARITY-2). `testdata/contract/tvt-usage/` holds a copy of tvt's golden file for Datadog and for Dynatrace. The tests run the real reader on the copies and check every parsed row, the refusal of the other vendor's file, and the whole `prune` command on the Dynatrace file. `scripts/sync-tvt-contract.sh` copies the files from a tvt checkout or module version and records the tvt commit and the SHA-256 of each, and a test fails when a copy was edited by hand. The reader and the CSV format are unchanged.
- Log panels in Perses: dashboard widgets that read logs are written as `LokiTimeSeriesQuery` panels, and `log_stream` widgets as `LogsTable` panels with `LokiLogQuery`, instead of text. Span panels stay text in Perses with `SPAN_PANEL_UNSUPPORTED`: the Perses Tempo plugin has no TraceQL metrics query. `make dashboards-lint` pins the Loki 0.7.1 and LogsTable 0.4.1 plugins. On the dashboard corpus written for Perses (the default), 157 panels are approximate and 17 manual, up from 154 and down from 20. A template variable in a Perses log panel is written as `${env}`, not Grafana's `${env:regex}`: Perses applies the regex format to the all value too, so that form would show nothing with All selected. Perses does not escape selected values, and the `TEMPLATE_VARIABLE` note of a Perses panel says what a value with a regex character does. A Perses log time series counts a fixed minute per point, and its `EVENT_PANEL_INTERVAL` note says what that leaves out or counts twice. The `EVENT_QUERY` note no longer says that only Grafana translates a log query.
- Template variables in dashboard log and span searches, for Grafana (OMK-LOGQL-3): `$env`, `env:$env.value` and `env:$env` become a regex match on Grafana's `${env:regex}` in LogQL and TraceQL, with a `TEMPLATE_VARIABLE` note, instead of a manual panel. The variable is written in a backtick string, so a selected value with a dot or another regex character stays a query Loki and Tempo can read. A variable on `status` keeps its name and matches without regard to case. The note says what differs from Datadog: All also keeps logs without the label, a negated variable matches nothing with All selected, a selected value with a backtick breaks the query, and a span attribute that is a number matches nothing. The variable is resolved in the search only, so the index and the group-by keep their text. These stay manual with `EVENT_TEMPLATE_VARIABLE`, which now says why, and keep the query as the widget wrote it: a variable in a quoted phrase or value, inside a value, in a key, in a range or comparison, in the group-by or the measure, a bare one among the values of a group, a bare `$env.value`, one the dashboard does not define, and a bare one whose prefix is missing or not a plain key. A variable on a span status, duration or HTTP status code (`@http.status_code`, `@http.response.status_code`) is manual with `SPAN_SEARCH_UNSUPPORTED`. 18 more conformance cases in `conformance/datadog-dashboard-events/`, and a test that fills each variable in the way Grafana's regex format does and reads the result as Loki and Tempo read strings. Not checked in a running Grafana, Loki or Tempo. Log and trace monitors keep a `$` literal.
- `opsmk assess` sizes a Dynatrace snapshot (OMK-DT-5). Nothing is translated, so it counts the grades in the snapshot (all manual) by kind and by panel, says how many dashboards are Notebooks, counts ready-made documents apart, names what the reader never reads (classic dashboards, metric events, classic SLOs, Managed clusters), and lists the assets whose parity is limited. With `--usage`, only a Dashboard with a row can be retired. Before, assess refused a Dynatrace snapshot.
- Parity status `limited`, for a Dynatrace query that reads a metric key under `dt.` or `builtin:`. A OneAgent or the platform produces those keys and a dual-write gateway does not carry them, so parity can never compare them. `limited` is never a pass. The rule is on the key's name and was not checked on a tenant with a OneAgent host.
- `opsmk parity panels` on a Dynatrace snapshot: no request is sent and `--open` is not needed. Each panel query is limited or unproven, with the reason.
- `opsmk extract --source dynatrace` writes what it counted and left out into the snapshot (`leftOut`: ready-made documents and other documents). An older opsmk refuses a snapshot that holds the new field.
- Recorded results of the three seeded Dynatrace `timeseries` queries over a fixed window (`testdata/dynatrace/platform/query_timeseries_*.json`, 0 bytes scanned), with a decoder that pins how they read. opsmk still sends no DQL of its own.
- The source side of Dynatrace alert parity, from a recorded result: a decoder for a DQL read of `dt.davis.events`, and the firings of a detector matched by its settings object id and grouped by the dimensions its query splits by. The seeded detector's firing history is recorded (`testdata/dynatrace/platform/query_davis_events_detector.json`, one billed query, 36,201 bytes scanned) with the series that made it fire. The pair stays unproven: no rule is translated, and `opsmk parity alerts` has no Dynatrace side.

### Changed

- The quick start in the README and in the getting started guide downloads the sample snapshot from the release's tag and runs `assess`, `translate` and `check` on it. It no longer needs a clone of the repository, so it works from the release files alone (OMK-REL-8).
- The release guide has a clean install check: before the tag on a local build, and on the draft release before it is published. A new container with no network and only the release files installs opsmk and runs the quick start (OMK-REL-8).
- An overall parity status is `unproven` when a check holds a status opsmk does not know. Before, such a check was skipped.
- `github.com/opsmastery/tvt` is pinned to the release tag `v0.2.0-rc2`, not to a commit of tvt's main (OMK-REL-7). The two imported packages, `pkg/parse/dql` and `pkg/parse/dtselector`, are the same at the tag as at the commit, so nothing opsmk reads or writes changes.

## [0.1.0-rc.4] - 2026-12-23

### Added

- Log monitors to LogQL: `opsmk translate` writes each Datadog log monitor as a Loki alerting rule in `loki/datadog-log-monitors.rules.yaml`, graded approximate with notes. Attributes are read as structured metadata, the way Loki stores OTLP logs, not with `| json`. Ported from the archived omk. See `docs/design/log-trace-monitors.md`.
- Trace-analytics monitors to TraceQL: each one is graded manual (Tempo has no alerting ruler), with a `TRACE_MONITOR_NO_RULER` note that gives the TraceQL span search and a TraceQL metrics query to build the alert on in Grafana. A status code wildcard such as `5*` becomes the range 500 to 599.
- Conformance cases for both: 16 in `conformance/datadog-logql/` and 8 in `conformance/datadog-traceql/`.
- Dashboard panels that read logs or spans, for Grafana: `opsmk translate --dashboards grafana` writes them as Loki panels (LogQL) and Tempo panels (TraceQL metrics), and a Datadog `log_stream` widget as a Grafana logs panel. Perses output keeps them as text panels with `EVENT_PANEL_AS_TEXT`. 12 conformance cases in `conformance/datadog-dashboard-events/`. See `docs/design/dashboard-log-span-panels.md`.
- `opsmk check` reads the Loki rule file and ties its rules to the report, like the Prometheus rule file.
- `opsmk extract --source dynatrace`: a read-only extract of Davis anomaly detectors, SLOs, and the tenant's own Dashboards and Notebooks through the Dynatrace platform APIs, with a platform token (`DT_ENVIRONMENT`, `DT_PLATFORM_TOKEN`). Built on answers recorded from a SaaS trial tenant. Ready-made documents are counted and left out. Classic dashboards, metric events and classic SLOs are not read. Every asset is graded manual: opsmk does not translate DQL yet, and `translate` and `assess` refuse a Dynatrace snapshot.
- Each Dynatrace query in a snapshot now says what it reads (`reads`: metric keys with the dimensions it splits and filters on, and tables) and its signal. The reading comes from Telemetry Value Tracker's DQL extractor, imported as a module, so both tools read a query the same way. A query that is not fully understood is marked assumed with the note `QUERY_READ_ASSUMED`, never read as empty.
- `lab/mockdt`: a mock of the Dynatrace platform API (https, loopback only, GET only) serving the scrubbed tenant fixtures, for trying `extract --source dynatrace` without a tenant.
- `opsmk prune --usage` reads Dynatrace rows from `tvt usage --source dynatrace` (`dynatrace:query-log-view`) for a Dynatrace snapshot. A row's id is the Dashboard's document id, the same id `extract --source dynatrace` gives the asset.

### Changed

- Release workflow: a manual run (`workflow_dispatch`) builds a snapshot, signs it with keyless cosign and verifies the bundle, without creating a release. See `docs/guides/releasing.md`.
- Docs: the `translate`, `assess`, `parity` and `collector-config` pages say what each command does with a Dynatrace snapshot, and the limitations list the Dynatrace gaps (masked literals in the query log, names-only query reading, no parity, no OneAgent or classic coverage) (OMK-DT-6).
- Go raised from 1.26.12 to 1.27.5 (`go.mod`, which the release build reads; the GitHub Action's default `go-version` is now 1.27). Telemetry Value Tracker, now a dependency, needs Go 1.27, and 1.27.5 holds the fix for GO-2026-7038.
- New dependency: `github.com/opsmastery/tvt` (Apache-2.0), for its `pkg/parse/dql` and `pkg/parse/dtselector` packages only. Both use the standard library alone. It is pinned to a commit of tvt's main, since no tvt release holds them yet.
- The Datadog reader parses log and trace-analytics monitor queries. A query that parses is graded approximate (`QUERY_PARSED_UNVERIFIED`), not manual (`QUERY_NOT_METRIC`). On the synthetic snapshot, 219 monitors are approximate and 21 manual, up from 216 and down from 24: the 3 log monitors now get a rule. Extract again to translate the log monitors of an older snapshot.
- The Datadog reader grades a dashboard widget query that reads logs or spans approximate (`EVENT_QUERY`) when it parses, not manual (`QUERY_NOT_METRIC`), and reads `log_stream` widgets as `logs` panels. On the dashboard corpus written for Grafana only, 158 panels are approximate and 16 manual, up from 154 and down from 20. Written for Perses, or both, the counts do not change.
- `opsmk prune` and `opsmk assess` refuse a usage row whose source names another vendor than the snapshot's. Before, the row was read as the snapshot's vendor and matched nothing.

## [0.1.0-rc.3] - 2026-12-18

Third release candidate, and the second one published. `v0.1.0-rc.2` was tagged on 2026-12-18 but never published: its release run failed at signing, and the tag was removed. Everything prepared for it ships here. Prune keeps what kept assets depend on, APM and integration mapping packs, distributions translated to histograms, Datadog proxy flags, and the ingest canary counted on Datadog. Still lab-validated: a run on one real estate is the gate for 1.0.

### Added

- `lab/mockdd`: a mock Datadog API (https, loopback only) serving the synthetic estate, for trying `extract` and `parity alerts` without an account. Ported from the internal prototype's mock lab.
- `opsmk parity ingest --vendor datadog` reads the vendor side from Datadog: the canary is counted there per minute of the window. The top-N check is unproven on Datadog, whose query API gives no per-window series count. `lab/scripts/datadog-canary.sh` runs it live through the lab gateway.
- Mapping packs `datadog-apm` (APM hits and errors of HTTP server spans to the spanmetrics connector's calls) and `datadog-integrations` (Redis memory, PostgreSQL connections, JVM heap). Unmapped metric names in the synthetic corpus drop from 11 to 6.
- The PromQL writer translates a Datadog distribution mapped to a Prometheus histogram: percentiles with `histogram_quantile`, avg as sum rate over count rate, sum as the sum's increase. min and max stay manual.
- `--api-url` and `--ca-file` on `opsmk extract`, `opsmk parity alerts` and `opsmk parity panels`: reach Datadog through a proxy, and trust a proxy's CA. The URL must be https; redirects are still never followed.
- ADR 0009: a translated query is never graded exact; parity on the user's data is the proof. `docs/limitations.md` says why the corpus shows 0 exact.

### Security

- CI runs govulncheck and gitleaks over the full history on every change. Before, both ran only by hand. Known gitleaks false positives are listed in `.gitleaksignore`.
- The GitHub Action pins `actions/setup-go` by commit SHA, like the workflows, and a CI job now runs the Action itself on translated output.
- Go toolchain raised from 1.26.7 to 1.26.12 (`go.mod`, which CI and the release build read). govulncheck found three standard-library advisories reachable from the code, all fixed in 1.26.12: GO-2026-7052 and GO-2026-7051 (excessive CPU use in `net/http`) and GO-2026-7049 (HTTP/2 proxy connection pooling). A fourth, GO-2026-7038 in `encoding/json`, affects Go 1.27 only and is fixed in 1.27.5.
- `scripts/lint-dashboards.sh` checks each Perses plugin archive against a pinned SHA-256 before extracting it. The plugin releases publish no checksums, so the pins come from a first download over https.
- `scripts/grafana-import.sh` passes the Grafana credentials to curl on stdin instead of `-u`, so they no longer show in the process list.

### Fixed

- `opsmk prune` and `opsmk assess` no longer propose retiring an asset that a kept asset uses: a monitor behind a monitor SLO, a member of a composite monitor, or a monitor or SLO a dashboard widget shows. Kept assets carry a `KEPT_FOR_DEPENDENT` note. The reader records these references in a new `dependsOn` field; prune warns about snapshots extracted without it.
- `opsmk parity alerts`: firings are now paired to match as many as possible. Pairing each old firing with the nearest new one could leave a later firing unmatched (old at 0 and 4 minutes, new at -4 and 3) and report a false fail.
- `opsmk parity alerts`: a Datadog group with two tags that become one label with different values (`a-b:1,a_b:2`) is no longer merged with another group; it is reported as a missing group under `datadog_group`.
- `opsmk translate`: a tag value Prometheus cannot take as a matcher (a wildcard value that is not valid UTF-8) now grades the query manual instead of crashing. Found by a new fuzz test of the parser and PromQL writer.
- `opsmk --version` and the `toolVersion` in reports said `dev` for a binary built with `go install` (and so in the GitHub Action); they now show the module version.
- `opsmk parity panels`: two Datadog tags that sanitise to the same Prometheus label (for example `k8s-pod` and `k8s_pod`) with different values used to overwrite each other in map order, so a run could differ from the last. The panel is now reported unproven with the two tags named.
- Release signing writes one Sigstore bundle, `checksums.txt.sigstore.json`, in place of the separate `checksums.txt.sig` and `checksums.txt.pem`. The cosign version the release workflow now installs refuses the two separate files, which failed the `v0.1.0-rc.2` release run at the signing step.

### Changed

- The synthetic corpus queries p99 on the latency distribution `trace.http.request`, not the legacy `trace.http.request.duration` gauge, which Datadog does not allow percentiles on.
- `opsmk mcp`, `opsmk serve` and `opsmk parity slo` are hidden from `--help` until they are built; they still exit with "not implemented yet".
- The example workflow uses the Action at a release tag instead of `main`, and checks rules with promtool 3.16.0, the version CI uses.
- The product spec and the AI-assistance notes moved out of the repository, with the spec sync script and `make spec-check`. Milestones stay in `docs/PLAN.md`. ADR 0004 no longer describes a hosted service.
- README quickstart: clone the repository for the synthetic estate, which is not in the release archive.
- The install guide verifies `checksums.txt` with `cosign verify-blob --bundle checksums.txt.sigstore.json`. `v0.1.0-rc.1` keeps its `.sig` and `.pem` files.

## [0.1.0-rc.1] - 2026-12-11

First release candidate. It is lab-validated: tested against a lab Datadog account (88% of the seeded estate translates as exact or approximate, against a 70% gate). A run on one real estate is the gate for 1.0, not for this release.


### Changed


### Security

- GitHub Actions in `ci.yml` and `release.yml` are pinned to full commit SHAs (the tag is kept in a comment), so a moved tag cannot change what runs in CI or in a release. Dependabot keeps the pins current.
- `.github/CODEOWNERS` makes the maintainer the owner of every path.

### Added

- `opsmk parity alerts --html FILE` writes the alert parity report as a self-contained HTML page: counts, a row per rule (failures first, then unproven, then passes) with old and new firing counts, drift and the groups that fired on one side only, and which unproven alerts got a promtool test. Golden-file tested; text from monitors and rules is escaped.
- Prune guide (`docs/guides/prune.md`), with Telemetry Value Tracker's `tvt usage --source datadog` as the usage source; `opsmk prune --help` names it.
- Release workflow: a `v*` tag builds archives for Linux and macOS (amd64, arm64), checksums signed with keyless cosign and SBOMs, as a draft GitHub release; pull requests that change the release setup build a snapshot first.
- `lab/scripts/failure-injection.sh`, the M0 gate. It stops each backend in turn and checks two things: the other keeps receiving at its baseline rate, and the stopped one is replayed from its sending queue after a restart. The lab gateway's OTLP exporters now have `file_storage` sending queues and retry for up to 15 minutes.
- SLOs to OpenSLO (docs/design/slo-openslo.md). `opsmk translate` writes each Datadog metric SLO as OpenSLO v1, one file per time window, in `openslo/`. A numerator of total minus errors becomes `bad` over `total`, and a warning threshold becomes a second objective. Queries go through the PromQL writer, so mapping packs and notes apply. Monitor and time-slice SLOs, and custom timeframes, are graded manual. `opsmk assess` counts approximate SLOs as review work, and `opsmk check` checks the files. CI validates them with `oslo validate` (`make slo-check`, oslo 0.13.0 from `scripts/install-oslo.sh`). Seven conformance cases are in `conformance/datadog-openslo/`, and a 23-SLO corpus is in `testdata/datadog/slos-snapshot.json`.
- The Datadog reader keeps an SLO threshold's `warning`.
- `--sample-interval` on `translate`, `assess` and `parity panels` (docs/design/counter-range.md). Counter and difference reads now cover at least four samples, with the default 1m interval giving `rate(x[4m])`. A count read over a wider range becomes `rate(x[R]) * step_seconds` and gets the note `COUNTER_RANGE_WIDENED`. Before, these reads used a range of one step and returned nothing at one sample a minute.
- Fixture evaluation in conformance (docs/design/fixture-evaluation.md): a case can carry synthetic series and the minutes, worked out by hand from Datadog's semantics, at which each rule's condition holds. The runner evaluates the generated rules in process with `promtest.Active`. Seven cases have fixtures. `exact` is allowed only with a passing fixture. Evaluation also showed that counter rules return nothing at a 60s sample interval; that is now a plan item.
- The Datadog parser handles negated tag filters (`{!env:dev}`, `{-env:dev}`), wildcards in tag values (`{host:web-*}`), keyword arguments (`interval='60m'`) and forecast windows (`max(next_1w):`). The writer emits `!=`/`!~` and anchored `=~` matchers (`TAG_EXCLUDED`, `TAG_WILDCARD`). It grades forecasts and keyword arguments manual (`FORECAST_WINDOW`, `KEYWORD_ARGUMENT`) instead of failing to parse them.
- The PromQL writer applies mapping-pack entries (docs/design/mapping-transforms.md): the OTel name, `where` matchers, tag renames, counter reads, `fold` and `scale`. Values stay in the vendor's unit, so thresholds keep their meaning. New notes: `METRIC_MAPPED`, `TAG_NAME_UNMAPPED`, `RESOURCE_ATTRIBUTE_LABEL`, `COUNTER_FUNCTION_ON_GAUGE`, `DERIV_ON_GAUGE`. Renamed tags are recorded in the rule annotation `opsmk_labels` and in panel targets, and alert and panel parity use them. Pack format: `read`, `fold`, and `resource` on renames. The host pack uses all three.
- CI runs promtool on every pull request: generated rules pass `promtool check rules` (`make promtool-check`) and generated alert tests pass `promtool test rules` (`make promtool-test`), with promtool 3.16.0 installed and checksum-verified by `scripts/install-promtool.sh`.
- Repository scaffold: canonical IR (`internal/ir`), grade roll-up and coverage (`internal/grade`), usage CSV and retire candidates (`internal/prune`), alert firing comparison (`internal/parity`), CLI skeleton (`opsmk`).
- Guards: `scripts/no-business-guard.sh`, `scripts/check-spec-hash.sh`.
- CI, release configuration, community files, architecture decision records.
- `Makefile` with the `make ci` gate, and a GitHub Actions workflow running it on Linux and macOS.
- Lab stack (`lab/`): gateway Collector with open and vendor branches, synthetic load, own or external open backend, and `make lab-verify`.
- Fidelity report writer (`internal/report`): coverage, most common note codes and one row per asset with grade, source query, translation and notes, as JSON, offline HTML and pull-request Markdown, with golden-file tests.
- `opsmk translate`: reads a snapshot and writes Prometheus alerting rules, the fidelity report and a list of metric names that need a mapping (`internal/translate`). Built-in mapping packs are embedded; `--mappings` and `--no-mappings` override them. Output is reproducible with `SOURCE_DATE_EPOCH`.
- Metric-name mapping packs (`internal/mapping`) and the first pack, Datadog host metrics to the OpenTelemetry hostmetrics receiver.
- Synthetic corpus of 240 Datadog monitors in the API's shape (`testdata/datadog/`), generated by `go test ./internal/source/datadog -update`, and a conformance test that runs the whole pipeline over it.
- Table-driven tests for every function the PromQL writer maps, with a test that fails when a mapping has no case.
- The PromQL writer's `Result.Exprs` gives each translated asset's critical expression.
- Prototype estate (`testdata/datadog/estate`): 5 dashboards with full widget definitions, 22 monitors of every type and 3 SLOs, copied from the earlier `opsmastery/omk` prototype with provenance recorded, and read through the reader in a test.
- `internal/synth`: deterministic generators for synthetic Datadog monitors (moved from the corpus test, output unchanged), dashboards and SLOs.
- `lab/ddseed`: seeds a lab Datadog account with a chosen number of assets (the prototype estate, then generated ones), with notifications stripped, every asset marked, idempotent `apply`, marker-only `destroy`, and its own write-scoped key.
- `opsmk extract` honours `DD_SITE` (or `DATADOG_SITE`) for Datadog sites other than datadoghq.com.
- Dashboards (M2): the Datadog reader fetches each dashboard's widgets and template variables and reads them into IR panels with per-panel grades; formulas are parsed (`lang.ParseDatadogFormula`); template variables become regex matchers. `opsmk translate` writes Perses and Grafana dashboards next to the rules (`internal/target/perses`, `internal/target/grafana`). A 45-dashboard corpus is pinned in the conformance suite.
- `make dashboards-lint` (`percli lint` with the pinned plugin schemas) and `scripts/grafana-import.sh` (imports into a Grafana and reads back).
- `opsmk assess`: estate size, grades, automatic share, retire candidates and an effort estimate, as text or JSON (`internal/assess`).
- Usage CSV accepts the `kind,id,last_used[,source]` layout of an audit-trail export.
- Parity (M3): `opsmk parity ingest` (step 0: canary, exporter counters, top-N series, rejection scan), `opsmk parity alerts` (Datadog monitor events against rule evaluation on the open backend; `--tests` writes `promtool test rules` cases for unproven alerts, `internal/parity/promtest`), `opsmk parity panels` (series comparison with documented tolerances). Query clients in `internal/parity/backend`.
- Lab parity setup: a `prometheus-vendor` backend, parity overlays and env files, and `lab/scripts/parity-gate.sh`.
- `opsmk prune`: marks idle assets retire in a new snapshot; `opsmk translate` reports retired assets for sign-off instead of translating them.
- `opsmk collector-config` (M4): dual-write gateway config for Datadog, New Relic, Dynatrace or any OTLP backend, with delta conversion on the vendor branch (or cumulative on the open branch), persistent queues, Datadog trace metrics, and an optional load-balancing tier (`internal/collector`). `make collector-validate` runs `otelcol validate` on every combination.
- `opsmk check` (M4): offline check of a migration repo: report consistency, rule grade labels, dashboard files, parity evidence and policy limits (`internal/gitops`). GitHub Action (`action.yml`) and an example workflow (`examples/github-actions/`).
- `make lab-up`, `lab-down`, `lab-verify`, `promtool-test` targets.

### Changed

- `opsmk translate` writes Perses dashboards only by default (ADR 0008). Use `--dashboards grafana` for Grafana JSON, or `both` for both. Without the flag, an output folder where an earlier run wrote Grafana dashboards keeps its formats. Grafana files the manifest does not record are left alone, with a warning on every run.
- `opsmk translate` refuses to replace a file in the output folder that its manifest (`.opsmk-generated.json`) does not record writing. Pass `--force` to replace it anyway. It never writes through a symlink in the output folder.
- `github.com/prometheus/prometheus` v0.316.0 (the bump in #10 did not land on `main`). PromQL and rule files are parsed through `prometheus.ParsePromQL` and `prometheus.ParseRuleFile`.

### Fixed

- Security review (docs/security-review.md): Datadog clients (the lab seeder too) follow no redirects, so the keys never reach another host; `DD_SITE` must be a Datadog domain; the Markdown summary neutralises `@` mentions, links and bare URLs from asset titles and escapes its heading; `opsmk extract` writes the snapshot 0600 through a temporary file and accepts `-` for standard output (`/dev/stdout`, `/dev/stderr` and `/dev/null` work too, and the status line then goes to stderr), but now refuses, before any API call, an output that is a symlink, named pipe, other device or other descriptor path such as a shell's `>(…)`: use `-o -` and pipe or redirect instead; `opsmk check` refuses report paths outside the repository and reads through `os.Root`; the reader bounds response size and page count.
- The synthetic monitor corpus (`internal/synth`) uses only query shapes Datadog accepts: no `last` time aggregator, `sum` over `.as_count()`, a forward forecast window, service-check thresholds within their check count, and anomaly thresholds between 0 and 1. Found by seeding a live account; grades are unchanged.
- `opsmk parity panels` averages the Datadog side over the same range as a widened counter read (`COUNTER_RANGE_WIDENED`), so a bursty counter panel no longer fails when the translation behaves as designed. The JSON report names the range (`datadogSmoothedOver`). A widened target that cannot be averaged like for like (a ratio formula, for example) is unproven, with the reason.
- `opsmk parity ingest`: the exporter-counter check no longer takes a counter's value from before a gateway restart (carried over by the lookback until the new process first exports) as the window's start value.
- `opsmk translate` removes stale files only inside the output folder (through `os.Root`): a file under a symlink is left in place, warned about once and no longer tracked. When a stale file cannot be removed, the run still records the files it wrote, so the next run does not ask for `--force`. A run with no monitors no longer deletes a rules file opsmk did not record writing; it warns instead. Refusing an output folder with no `.opsmk-generated.json` now says the manifest is missing.
- `opsmk parity alerts` matches a simple (ungrouped) Datadog monitor's events to its migrated rule. The v2 events API reports such a monitor's group as `*`, which became a label named `_`, so every simple monitor showed as a mismatch. Found against a live account.
- `opsmk collector-config --load-balancer` generates matching transports on both tiers (`--tier-tls tls`, the default: TLS gateway receivers and CA-verifying load-balancer exporters; or `insecure`: plaintext on both). Before, TLS exporters faced a plaintext gateway.
- `opsmk check` accepts ingest parity only when the summary and all four checks pass, and treats an alert entry without a valid status as no evidence. Finding messages are kept to one line.
- The GitHub Action still reports (summary, annotations, `ok=false`) when the check fails, prints the raw output with workflow commands disabled, and escapes annotation files and messages.
- The example workflow expands the rule and test globs on the runner and mounts the workspace at the same path, so promtool gets real files.
- Mapping entries from a vendor count or rate are no longer "simple": a bare query on them needs `increase()` or `rate()` on the OTel counter, so the name stays unmapped and the unmapped list names the conversion (review on #11).
- `opsmk parity alerts` compares a multi-alert group by group (a firing for one host never matches another's), applies `for:` to each alert instance, seeds each group's state from the 7 days before the window, and reports a monitor with no events as unproven instead of failed.
- `opsmk parity alerts` splits long range queries so the default 14-day window at a 1-minute step stays within Prometheus's 11,000-point limit.
- `opsmk parity ingest`: an earlier canary run (`--run`) is measured against the vendor side's sample count; send and enqueue failures are queried separately, so neither hides the other; the top-N check counts the other side within the same `--match` selector.
- `opsmk parity panels` renames Datadog label names as the translator does, pairs a lone series with different labels only when one side is unlabelled, skips dashboards retired by prune, and escapes template-variable defaults for the quoted PromQL string.
- `opsmk translate` removes the files a previous run in the same folder wrote and this run does not (a dashboard retired by prune, the rule file once no monitor is left), using a manifest (`.opsmk-generated.json`); files it did not write are kept.
- `lab/scripts/parity-gate.sh` requires the clean run to pass all four ingest checks, not merely to avoid failing.
- Links back to the original assets follow the extracted Datadog site (for example `app.datadoghq.eu`, `us3.datadoghq.com`) instead of always pointing at the US site.
- The Markdown fidelity summary enforces a document-wide size budget (titles and notes are clipped, the note-code table is capped), so it fits a pull-request description whatever the estate.
- `lab/ddseed`: generated monitors' thresholds now agree with their queries (the corpus's deliberate mismatches and generic thresholds were rejected by the monitor API); composites carry no thresholds and anomaly monitors get `threshold_windows`.
- `scripts/lint-dashboards.sh` publishes a plugin to its cache only after the download and extraction succeed.
- Datadog reader now matches the documented API: the monitor list is a bare array with integer ids, paged with `page` and `page_size`; dashboards are paged with `count` and `start` and titled by `title`; SLOs are listed under `data` and paged with `limit` and `offset`, and a metric SLO's numerator and denominator are read as two queries. Before this, real monitor responses would not have decoded and SLOs would have come back empty.
- Datadog reader retries HTTP 429 after `X-RateLimit-Reset` seconds (capped at 60 s, at most 5 retries) and quotes at most 512 bytes of an error body.
- Monitor names with Datadog template variables (such as `{{host.name}}`) no longer break the rule file: annotations escape template syntax, and the monitor gets a `TEMPLATE_VARIABLES_LITERAL` note. Found on the first run against a real account.
- The Markdown fidelity summary is capped so it fits GitHub's pull-request description limit on large estates.
