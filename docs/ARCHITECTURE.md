# Architecture

## The pipeline

```
source system --(read-only API)--> reader --> ir.Snapshot
                                                  |
                       usage evidence --> prune --+--> retire list
                                                  |
                  mapping packs --> lang (parse) --> grade --> target writers --> files in Git
                                                                         |
dual-write Collector --> both backends --> parity ingest (Step 0) --> parity alerts | panels | slo --> report --> pull request
```

Verify has two stages. Asset parity is meaningless until both backends are shown to hold the same data, so ingest parity is a gate in front of it.

## Canonical IR

`internal/ir` is the only model that crosses package boundaries. A reader turns a vendor's JSON into `ir.Asset` values (dashboard, monitor, SLO, route) whose queries carry the source text and, once parsed, an `ir.Expr` syntax tree. A writer turns graded assets into one output format. With a canonical IR, N sources and M targets cost N + M components, not N times M converters, and Grafana to Perses uses the same path as Datadog to Perses. See [ADR 0001](adr/0001-canonical-ir.md).

## Packages

| Package | Responsibility |
|---|---|
| `internal/ir` | Asset, query and snapshot model; validation, including "never translate silently" |
| `internal/source` | One reader per source system: `datadog` (monitors, dashboards, SLOs) and `dynatrace` (Davis anomaly detectors, platform SLOs, and the tenant's own Dashboards and Notebooks, through the platform APIs; extract only) |
| `internal/lang` | Hand-written parsers: metric queries to `ir.Expr`, and Datadog log and span search. For Dynatrace it lists what a query reads (`ir.Reads`) through Telemetry Value Tracker's DQL and metric selector extractors, imported as a module, so both tools read a query the same way |
| `internal/mapping` | Metric name and unit mapping packs (the shipped packs are embedded from `mappings/`) |
| `internal/grade` | Fidelity roll-up and coverage |
| `internal/target` | One writer per output format: `prometheus` (rules and panel queries), `loki` (log monitors to LogQL rules), `tempo` (trace-analytics monitors to TraceQL, manual, no rule), `perses` (also Loki panels for log widgets), `grafana` (also Loki and Tempo panels for log and span widgets), `events` (log and span panels, shared by both dashboard writers), `openslo` |
| `internal/prune` | Usage evidence and retire candidates |
| `internal/parity` | Ingest, alert, panel and SLO comparison |
| `internal/parity/backend` | Query clients: Prometheus API, Datadog metrics query and monitor events (read-only) |
| `internal/parity/promtest` | `promtool test rules` generator for alerts that never fired, evaluated in process |
| `internal/assess` | Estate assessment: counts, grades, retire candidates, effort model |
| `internal/collector` | Dual-write gateway Collector config generator (ADR 0003) |
| `internal/report` | Fidelity report as JSON, offline HTML and pull-request Markdown; parity report later |
| `internal/translate` | Snapshot to rules and reports: runs mapping, writer and report together, with no I/O |
| `internal/gitops` | Repo layout, pull request payloads, offline check |
| `internal/mcpserver` | Read-only MCP server |
| `internal/cli` | Cobra commands; thin |

## Dual-write

During the verification window the Collector sends the same telemetry to the old backend and the new open one.

```mermaid
flowchart LR
  A[Apps and agents] --> G[Gateway Collector: tail sampling, spanmetrics]
  G --> F{forward}
  F --> V[Vendor branch: cumulative to delta, own queue]
  F --> O[Open branch: own queue]
  V --> VB[(Vendor backend)]
  O --> OB[(Open backend)]
```

Rules, with the reasons in the ADRs:

1. **Sample before the split**, so both backends hold the same traces.
2. **Cumulative on the wire, delta at the edge** for backends that need it ([ADR 0003](adr/0003-temporality.md)).
3. **One queue per branch**, so one backend's outage does not block or drop the other.
4. **Compute derived metrics once** and send them to both sides; vendor-computed ones are graded approximate.
5. **Treat partial success as an error.** Rejected data points are where data silently disappears.

Reference configurations live in `deploy/collector/`.

## Ingest parity (Step 0)

Canary signals with known values, exporter counters against backend ingest counters, a top-N series comparison, trace-ID set comparison, log fingerprints, and a scan for backend rejections, all over windows that ended after the longest ingest lag. Failure stops the run and names the exporter branch.

## Data handling

Translation runs where the credentials are: in the CLI on the customer's machine or in a customer-side agent. Raw vendor JSON stays there. Reports and the IR carry grades and notes. See [ADR 0004](adr/0004-translate-locally.md).

## What is deliberately not here

No telemetry storage and no query engine of our own. Parity queries the customer's backends. Comparison is done in Go ([ADR 0005](adr/0005-comparison-in-go.md)).
