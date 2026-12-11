<!-- spec-sha256: 7982933df4c8042f0056300553ed07b719ddf7e1331ef169f84f8996f42d7062 | source: Claude doc 80cc6bed-a70c-4557-bff5-c13277a62c5a, tab "Spec" | synced: 2026-12-11 -->

# Spec: Observability Migration Kit

2026-11-28 · Jason Vance

## Summary

The Observability Migration Kit moves the assets locked inside a vendor (dashboards, monitors and SLOs) into open formats, and proves the result behaves the same. It is vendor-neutral: it converts to Prometheus rules, Perses or Grafana dashboards, and OpenSLO, not to any one paid platform.

- **Extract** every dashboard, monitor and SLO from Datadog, New Relic or Splunk through their APIs.
- **Prune** what nobody uses, using TVT's usage graph, so it is retired instead of migrated.
- **Translate** queries and assets into open formats, grading each one: exact, approximate, or needs a human.
- **Verify** parity: old and new alerts are replayed on the same data and must fire at the same times.

The outcome: a migration a team estimated at six months becomes a few weeks of reviewing a coverage report, with evidence that nothing important was lost.

## Problem, evidence and users

Moving telemetry collection to OpenTelemetry is largely solved; moving the content built on top of it is not. That content is the real lock-in.

| Signal | Detail | Source |
| --- | --- | --- |
| Scale of the work | A typical customer quote: 400 dashboards and 1,200 monitors, estimated at 6 months | [groundcover](https://www.groundcover.com/blog/escaping-datadog-how-we-built-an-automated-observability-migration-tool) |
| Every converter serves one vendor | groundcover, Chronosphere and Elastic each convert into their own platform | [Chronosphere](https://chronosphere.io/?p=17080), [Elastic](https://www.elastic.co/observability-labs/blog/migrate-datadog-grafana-dashboards-alerts-to-kibana?linkId=1025433229) |
| Neutral options are thin | Grafana's Datadog dashboard translation is internal tooling for Enterprise customers | [Grafana docs](https://grafana.com/docs/plugins/grafana-datadog-datasource/v3.6.1/hosted) |
| Engineers are doing it by hand | Forum users migrating to Grafana describe hundreds of panels per dashboard and fall back to manual work with ChatGPT | [Grafana community](https://community.grafana.com/t/is-there-a-easy-way-to-migrate-datadog-dashboards-to-grafana/156751) |
| Collection is already portable | The Collector's Datadog receiver accepts existing Datadog Agent traffic with no app changes | [Dash0](https://dash0.com/guides/migrating-from-datadog-to-opentelemetry-and-dash0) |

Why migrations stall:

- **Query languages don't map one to one.** Datadog, NRQL and SPL each have functions with no exact PromQL equivalent, so naive conversion silently changes meaning.
- **Nobody knows what's safe to drop.** Teams migrate everything because they can't prove which dashboards and monitors are unused.
- **No proof of equivalence.** Without evidence that new alerts fire like the old ones, cutover dates keep slipping and both platforms run (and bill) in parallel.

### Users

| User | Job to be done |
| --- | --- |
| Platform / observability lead | Leave a vendor without losing coverage or breaking on-call |
| SRE and on-call teams | Trust that the new alerts catch what the old ones caught |
| Engineering leadership / FinOps | Cut the overlap period when both platforms are paid for |
| Consultancies and MSPs | Run repeatable migrations for many clients |

## Goals and non-goals

### Goals

1. Translate at least 80% of a typical Datadog estate's monitors and dashboard panels automatically, graded exact or approximate, with the rest flagged clearly for a human.
2. Never translate silently: every asset carries a fidelity grade and a plain-English note on anything that changed meaning.
3. Prove parity: for every migrated alert, show whether old and new would have fired at the same times over a replay window.
4. Retire before migrating: assets unused for 90 days are listed for retirement, not converted.
5. Output is plain files (YAML and JSON) in Git, reviewed through pull requests, deployable with standard tooling. Assets land in the customer's own IaC repo, in the format they already use, with the owners who manage them.

### Non-goals

- **No backend of our own.** The kit outputs open formats; it does not store or query telemetry.
- **Not collection migration.** Moving agents and SDKs to OpenTelemetry is already well served; the kit starts from the assets.
- **No vendor-specific target.** Targets are open standards. A vendor can import them, but the kit never optimizes for one platform.
- **No automatic cutover.** Humans decide when the old platform is switched off.

## How it works

Five steps, with parity as the gate: an asset only reaches a pull request once it has been shown to behave like the original.

*[Diagram: Migration flow · 5 steps, parity gate — see docs/ARCHITECTURE.md]*

Extraction is read-only. Pruning uses TVT's usage graph (or a usage export) to retire unused assets before any translation work. Translated assets are replayed against dual-write data; failures loop back with a note explaining what changed. Approved assets land as a Git pull request, and humans choose the cutover date.

## Translation scope

The kit parses each source query language into a syntax tree and rebuilds it in the target language, rather than pattern-matching strings. Chronosphere has [described this approach](https://chronosphere.io/?p=17080) for Datadog to PromQL; the kit makes it open and multi-source.

### Sources and targets by phase

| Source | Assets | Queries become | Phase |
| --- | --- | --- | --- |
| Datadog | Monitors, dashboards, SLOs | PromQL (metrics), LogQL (logs), TraceQL (traces, later) | MVP |
| New Relic | Alert conditions, dashboards, service levels | PromQL / LogQL from NRQL | v1 |
| Splunk | Saved searches, alerts, dashboards | LogQL from a supported SPL subset | v1 |
| Dynatrace | Metric events, dashboards, SLOs | PromQL | Later |
| BMC PATROL / SCOM | Monitor and threshold definitions | Prometheus alert rules on OTel metrics | Later |

| Asset type | Open target |
| --- | --- |
| Monitors and alerts | Prometheus alerting rules (YAML) |
| Dashboards | Perses dashboards (default) or Grafana JSON |
| SLOs | OpenSLO YAML, compiled to burn-rate rules with Sloth or Pyrra |
| Notification routing | Alertmanager routes, with owners carried over from tags |

### Fidelity grade for every asset

| Grade | Meaning | What happens |
| --- | --- | --- |
| Exact | Same semantics, same data | Auto-approved after parity check |
| Approximate | Close equivalent; a function, rollup or window differs | Note explains the difference; parity check decides |
| Manual | No safe translation (unsupported function, custom widget) | Placeholder with the original query and a task for a human |
| Retire | Unused for 90 days per TVT, or duplicates another asset | Listed for sign-off; not migrated |

Metric names are mapped through a mapping file (vendor name to OTel semantic convention name), seeded with common integrations and editable per customer, so translated queries point at the metrics the Collector actually produces.

### Open-source tools to migrate to and from

Many migrations are open source to open source: legacy check-based tools to Prometheus, ELK to Loki, Grafana to Perses, or between OTel-native platforms. Supporting these in both directions makes the kit useful to the whole community, not only to people leaving a paid vendor, and proves the formats really are portable.

| Tool | Category | From (source) | To (target) | Assets handled | Phase |
| --- | --- | --- | --- | --- | --- |
| Prometheus + Alertmanager | Metrics, alerting | Yes | Yes (core target) | Alert and recording rules, routes, silences | MVP |
| Grafana (OSS) | Dashboards | Yes | Yes | Dashboard JSON, Grafana-managed alerts | MVP |
| Perses (CNCF) | Dashboards as code | Yes | Yes (default target) | Perses dashboards; [Perses already imports Grafana JSON](https://developers.redhat.com/articles/2026/04/02/red-hat-build-perses-cluster-observability-operator) | MVP |
| Thanos, Mimir, Cortex | Prometheus long-term storage | Yes | Yes | Same rule format through each ruler API: near-exact | MVP |
| VictoriaMetrics (vmalert) | Metrics | Yes (MetricsQL extensions graded approximate) | Yes (PromQL compatible) | Rules, dashboards | v1 |
| Loki | Logs | Yes | Yes | LogQL alert and recording rules | v1 |
| Elasticsearch / Kibana, OpenSearch | Logs, dashboards | Yes | Later | Kibana and OpenSearch Dashboards saved objects, Watcher and alerting rules | v1 (source) |
| Zabbix | Legacy infrastructure monitoring | Yes | No | Triggers, templates, host groups mapped to Prometheus rules plus exporter suggestions (node, SNMP, blackbox) | v1 |
| Nagios / Icinga 2 | Legacy check-based monitoring | Yes | No | Service checks mapped to rules; plugins mapped to exporters | v1 |
| SigNoz | OTel-native platform (ClickHouse, MIT) | Yes | Yes | Dashboards, alerts (PromQL and query-builder alerts) | v1 |
| OpenObserve | OTel-native platform (object storage, AGPL) | Yes | Yes | Dashboards, alerts | Later |
| ClickStack (HyperDX) | OTel-native platform (ClickHouse) | Later | Yes | Dashboards, alerts | Later |
| Graylog, Netdata | Logs; host metrics | Yes | No | Alert conditions and health alarms | Later |
| Sloth, Pyrra, OpenSLO | SLOs | Yes | Yes | SLO definitions, compiled to burn-rate rules | MVP (target) |

The most common open-source moves the kit should demo first:

1. **Grafana to Perses** (and back): cheap to build, shows portability on day one.
2. **Zabbix or Nagios to Prometheus**: a huge install base and a well-known slog. Experienced engineers advise auditing first and cutting the checks nobody cares about; one practitioner puts it at 40% ([grokdatum](https://grokdatum.github.io/grokdevops-wiki/library/war-stories/the-migration/the-observability-migration)). Network devices are a known trap: SNMP checks need `snmp_exporter` and MIB setup, or they silently disappear.
3. **ELK to Grafana + Loki**: Kibana saved objects and Watcher rules into dashboards and LogQL rules.
4. **Between OTel-native platforms** (SigNoz, OpenObserve, ClickStack): collection is a Collector endpoint change, but dashboards and alerts still have to be rebuilt by hand today ([OpenObserve](https://openobserve.ai/signoz-alternative/)).

MVP impact: Grafana and Perses in both directions, and Prometheus-compatible targets, are added to the MVP (about 1 extra week). Zabbix, Nagios/Icinga, Kibana and SigNoz move into the v1 phase alongside New Relic and Splunk.

## Dual-write and parity design

Details are in the repository's architecture notes and ADRs 0003 to 0006.

- **One canonical IR.** Every source reads into one intermediate form and every target writes from it (N readers plus M writers, not N×M converters). Grades are exact, approximate, manual or retire; anything not exact carries a note.
- **Branching Collector.** A gateway Collector uses the forward connector to give each backend its own pipeline and persistent queue, so one slow or failing backend cannot starve the other. Tail sampling happens before the split, with trace-ID routing, so both backends keep the same traces. Derived metrics (span metrics versus a vendor's APM statistics) are computed once and graded approximate.
- **Temporality.** Cumulative on the wire; converted to delta at the vendor-branch edge in the gateway tier, because Datadog, New Relic and Dynatrace prefer or require delta (Dynatrace drops cumulative counters and histograms). Partial-success responses from OTLP are alerted on, since a 200 can hide rejected points.
- **Ingest parity first (step 0).** Before any alert or panel is compared: canary signals, exporter counters against each backend's ingest counters, a top-N series diff, trace-ID set comparison, log fingerprints, a rejection scan and a settle window. Asset parity only counts once ingest parity passes.
- **Alert parity rule.** Every old firing is matched within 5 minutes and extra firings stay at or under 10%. Alerts that never fired are unproven; the kit generates `promtool test rules` cases for them.
- **Dashboard verification layers.** L0 static checks, L1 conformance corpus, L2 data parity, L3 visual diff (assist only), L4 human review.
- **MCP.** The kit can run as a read-only MCP server so AI assistants can query assessments and reports. Extraction stays on vendor REST APIs; vendor MCP servers are used for lookups only.
- **Platform order.** Grafana is the hub target; Datadog is the MVP source, then New Relic, then Dynatrace. Agent-based estates (Dynatrace OneAgent, New Relic agents) are marked parity-limited.

## Parity verification

Parity checking is what makes the kit trustworthy, and what no converter offers today. It runs during a dual-write window, when the Collector sends the same telemetry to both the old vendor and the new open backend.

| Asset | How parity is measured | Pass rule (default, configurable) |
| --- | --- | --- |
| Alerts | Pull the old monitor's firing history from the vendor API; evaluate the new rule over the same window with range queries; compare firing intervals | Every old firing matched within 5 minutes; no more than 10% extra firings |
| Dashboard panels | Query both sides for the same time range and compare the series point by point | Median relative difference under 5% |
| SLOs | Compare error-budget consumption across the window | Within 1 percentage point |

The parity report lists, per asset: matched, missed firings (the dangerous case), extra firings (noise), timing drift, and a pass or fail. Failures link to the translation note so a reviewer sees why the meaning changed.

Default window is 14 days of dual-write data. Rare alerts that never fired in the window are marked "unproven" rather than passed; for these, the kit can backfill synthetic data that crosses the threshold to show the new rule would fire.

## IaC catalog: what's in Datadog against what's in code

Before anything is translated, opsmk catalogs every Datadog asset against the infrastructure-as-code that manages it, the way tvt maps every signal to its readers. The catalog says who owns each asset, where it lives in code, and whether code and Datadog still agree. Click-ops assets are where migrations lose things, so they're called out first.

| State | What it means | What opsmk does |
| --- | --- | --- |
| Managed | In Datadog and in IaC, with matching content | Translate it and land it in the same repo, with the same owners |
| Click-ops | In Datadog only, created or kept in the UI | Flag it for an owner; translate it into the repo the owner picks |
| Drifted | In both, but edited in the UI since the last apply | Show the diff; a person picks which version is the truth before translating |
| Orphaned in code | In IaC but missing or broken in Datadog | Report it; never translate it |

- **Inputs:** the Datadog snapshot from `opsmk extract datadog`, plus Terraform or OpenTofu state and plan JSON (`terraform show -json`), the HCL files themselves, and CloudFormation templates. Pulumi later.
- **Matching:** each Datadog dashboard, monitor and SLO ID is matched to its resource address (for example `datadog_monitor.checkout_latency`), its file and line, and its owners from `CODEOWNERS` or the repo's reviewers.
- **Output:** `catalog.json` and a catalog section in the assessment report, with counts per state per team. A typical finding reads: 38% of monitors exist only in the UI.
- **Read-only, always.** opsmk never runs `terraform plan` or `apply`. It reads files the customer exports or points it at.
- **State files hold secrets.** opsmk reads only resource IDs, addresses and the attributes it compares, never stores other values, and refuses to write state content into reports or snapshots.
- **Feeds the rest:** `opsmk prune` says what nobody uses, the catalog says who owns the rest, and delivery uses it to pick the repo, the format and the reviewers.

## Delivery: landing migrated assets safely

opsmk never writes to Grafana, Perses or a Prometheus ruler. Translated assets land as a pull request in the customer's repo, deploy through their own pipeline, and run in shadow mode until parity passes. Datadog stays live until a person signs off the cutover, so rollback is reverting a PR.

1. **One neutral copy.** opsmk's plain files (Grafana or Perses dashboards, Prometheus and Loki rules, OpenSLO) are the source of truth. Each deploy method gets a thin generated wrapper, so moving to another system later means a new wrapper, not a re-migration.
2. **IaC-native output.** `opsmk deliver` writes the wrapper the customer already uses, into the repo the catalog names, and opens a draft PR with the catalog's reviewers.
3. **Stable IDs.** Every dashboard and rule ID comes from its Datadog ID (for example `opsmk-dd-<id>`), so a re-run updates the same asset instead of creating a duplicate. Output for the same snapshot is already byte-identical.
4. **Validate before the PR.** `promtool check rules`, `percli lint` or a Grafana dashboard schema check, and a check that every data source UID exists in the target.
5. **Shadow mode.** Assets deploy into a labeled, read-only migration folder. New alerts route to a test contact point, not the pager, so nobody is paged twice during dual-write, until `opsmk parity alerts` passes.
6. **Cutover is its own PR.** A person approves it: alerts move to the real contact points, dashboards move to their final folders, and only then are the Datadog copies retired.

| Deploy method | What opsmk writes |
| --- | --- |
| Terraform or OpenTofu, Grafana provider | `grafana_dashboard` resources pointing at the JSON files, `grafana_folder`, and rule groups |
| Grafana file provisioning | Dashboard provider YAML plus the JSON files, in the provisioning path |
| Grafana Git Sync | JSON files in the synced repo folder |
| Perses as code | Perses resources for `percli apply` from the customer's pipeline |
| Prometheus or Mimir rules | Rule files in the rules repo, or `PrometheusRule` resources for the Prometheus Operator |

## MVP, roadmap and tech stack

The MVP migrates Datadog monitors and dashboards to Prometheus rules and Perses, with fidelity grades and alert parity, in about 10 weeks of focused work.

### MVP acceptance criteria

- [x] `opsmk extract datadog` pulls monitors, dashboards and SLOs through the Datadog API into a local snapshot (JSON), read-only credentials only.
- [x] Datadog metric query parser covers the 30 most-used functions and aggregations; every asset gets a fidelity grade and translation note.
- [x] Output: Prometheus alerting rules, Perses dashboards and OpenSLO files in a Git-ready folder, valid under `promtool check rules` and `percli lint`.
- [x] `opsmk prune` reads TVT's usage graph (or a plain usage CSV) and marks assets for retirement.
- [x] `opsmk parity alerts` compares old firing history against new rules over a window and writes the parity report (HTML + JSON).
- [x] Tested on a lab Datadog account mirroring the OTel demo app. The release candidate is lab-validated; one pilot customer's real estate is the gate for 1.0.

### Roadmap (weeks from start)

1. **Weeks 1 to 4: Datadog translation core.** Extractor, query parser, PromQL and Perses writers, fidelity grading, metric mapping file. Gate: 70% of the lab estate translates as exact or approximate.
2. **Weeks 5 to 10: Prune and parity.** TVT integration, alert parity, dashboard parity, coverage report. Gate: one pilot customer runs it on a real estate.
3. **Weeks 11 to 14: IaC catalog and delivery.** Catalog from Terraform, OpenTofu and CloudFormation; opsmk deliver with IaC-native wrappers, stable IDs, shadow mode and a separate cutover PR. Gate: on the pilot estate every asset has a catalog state, and a migrated set lands through the customer's own repo in shadow mode, then cuts over by PR.
4. **Months 3 to 5: More sources.** New Relic (NRQL) and a Splunk SPL subset to LogQL; SLO parity; Grafana JSON output. Gate: two customer migrations delivered.
5. **Months 6 to 12: Scale and legacy.** Dynatrace, PATROL and SCOM monitor import, bulk review UI, mapping files shared by the community.

### Tech stack

| Layer | Choice | Why |
| --- | --- | --- |
| Core and CLI (`opsmk`) | Go | The official Prometheus PromQL parser and printer, and the Perses Go SDK, are Go |
| Source parsers | Hand-written grammars per vendor language | Produces a syntax tree that can be checked and graded, not regex rewrites |
| Snapshots and reports | JSON on disk; static HTML reports | Works offline and air-gapped; easy to diff in Git |
| Parity engine | Range queries against both backends, comparison in pure Go (DuckDB optional behind a build tag, ADR 0005) | Fast interval and series comparison without a server |
| Validation | `promtool`, `percli`, OpenSLO `oslo` | Output is checked by each standard's own tooling |
| AI assist (optional) | LLM suggestions for "manual" assets only, always marked as suggestions | Speeds up the long tail without hiding uncertainty |

### Risks

| Risk | Impact | Mitigation |
| --- | --- | --- |
| Vendor API terms limit bulk export | High | Use only documented, customer-authorized APIs; customers run the extractor themselves |
| Query semantics differ in subtle ways (rollups, missing-data handling) | High | Fidelity grades, translation notes and mandatory parity checks; never claim "exact" without proof |
| Dual-write window costs the customer extra | Medium | Keep it to 14 days; use TVT to shrink what's dual-written |
| Long tail of custom widgets | Medium | Mark as manual with clear tasks; optional AI suggestions |

### Open questions

- [x] Default dashboard target: Perses (open standard, CNCF) or Grafana JSON (larger install base)?
- [x] Decided: Observability Migration Kit, repo opsmastery/migration-kit, CLI opsmk.
- [ ] Which IaC tool does the pilot customer use for Datadog and for Grafana (Terraform, OpenTofu, CloudFormation, Pulumi, Git Sync), and which repos hold them?
