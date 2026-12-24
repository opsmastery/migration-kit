# Design: parity engine (M3)

Status: implemented with M3. Tier A parts: ingest parity (Step 0), alert parity wiring, panel parity tolerances.

Parity runs during a dual-write window: the gateway Collector sends the same telemetry to the old vendor and to the open backend (ADR 0003). Comparison is pure Go (ADR 0005). Every check returns `pass`, `fail` or `unproven`, with the numbers behind it; `unproven` is never counted as a pass. A fourth result, `limited`, exists for Dynatrace: the query reads a key only a OneAgent or the platform produces (`dt.*`, `builtin:*`), the gateway never carries it, and so no window can ever compare it. `limited` is never a pass, and an overall status is `limited` only when nothing failed and nothing is unproven.

For a Dynatrace detector, old firings come from Davis events (`dt.davis.events`), kept by `dt.settings.schema_id` = `builtin:davis.anomaly-detectors` and `dt.settings.object_id` = the monitor's origin id. An event stored several times counts once in its latest state, an `ACTIVE` event fires to the window's end, and firings are grouped by the dimensions the detector's query splits by. Until a rule is translated the new side is missing, so the result is `unproven` with the old count, never a pass or a fail (`parity.SourceOnly`). Only the reading of a recorded result is built; no command sends the query.

## Backends

`internal/parity/backend` defines one small interface per side:

```go
type Series struct { Labels map[string]string; Points []Point } // Point{T time.Time; V float64}
type Querier interface {
    QueryRange(ctx, query string, start, end time.Time, step time.Duration) ([]Series, error)
}
```

- **Prometheus** (`backend.Prometheus`): `GET /api/v1/query_range` and `/api/v1/query`. Works for Prometheus, Mimir, Thanos and VictoriaMetrics. Optional bearer token or basic auth from the environment.
- **Datadog** (`backend.Datadog`): `GET /api/v1/query?from&to&query`; `from` and `to` in seconds, each series' `pointlist` as `[milliseconds, value]`, its tags in `tag_set` (falling back to the comma-separated `scope`). Needs the `timeseries_query` permission. Read-only; same keys and site as `opsmk extract`. (Datadog recommends the v2 `POST /api/v2/query/timeseries`; v1 is used because it takes the same query string the monitors and widgets hold.)

Both are mocked with `httptest` in unit tests.

## Step 0: ingest parity

Asset parity only counts once ingest parity passes. `opsmk parity ingest` runs these checks over a window that ends a settle time before now (default 5 minutes; late points still arriving are not loss):

| Check | Data | Pass rule (default) |
|---|---|---|
| Canary | A known gauge `opsmk_canary` with label `run=<id>`, written by `opsmk parity ingest --emit` through the gateway's OTLP/HTTP intake at a fixed interval | Each side holds at least 99% of the expected samples: the number sent, or for an earlier run (`--run`) the number the vendor side holds |
| Exporter counters | The gateway's own metrics (`:8888`): `otelcol_exporter_sent_metric_points` per exporter (one per branch) | Each branch's sent count is within 1% of the intake branch's; `otelcol_exporter_send_failed_*` and `otelcol_exporter_enqueue_failed_*`, each queried on its own, did not grow (a failure counts even if a retry delivered the points) |
| Top-N series diff | `count by (__name__)` within `--match` on the reference side; the same metric names, within the same selector, on the other side (through the name mapping) | For the N (default 20) largest metrics, the other side holds at least 99% of the series. Metrics missing entirely are listed |
| Rejection scan | Gateway refusals (`otelcol_receiver_refused_*`), Prometheus OTLP and TSDB rejections (`prometheus_tsdb_out_of_bound_samples_total`, `prometheus_tsdb_out_of_order_samples_total`, `prometheus_http_requests_total{handler="/api/v1/otlp/v1/metrics",code=~"4..|5.."}`) | No increase during the window |

Counters are compared as their summed values at the window's end minus their summed values at its start, so a long-running gateway does not need restarting, and a series created inside the window (the canary's HTTP transport, an exporter's first point) counts from 0. `increase()` is not used for these: it extrapolates each series from its own first and last samples, so series created at different scrapes disagree by a percent or two with nothing lost (seen on the lab). Both counters come from the same scrape, so the edges line up. A gateway restart resets the counters, which the subtraction cannot see through: if `min(otelcol_process_uptime)` at the window's end is shorter than the window plus a minute, or a counter went down, the check is unproven, not failed. The lab gate waits for the restarted gateway to be up for over a minute before it starts the window.

With `--vendor datadog` the vendor side is Datadog itself. The canary is counted with `sum:opsmk_canary{run:<id>}.rollup(count, 60)`, summing the per-minute counts whose minute starts inside the window, so only whole minutes count. The top-N check is unproven: Datadog's query API returns values, not a count of series per metric for a window, and the Metrics Summary volumes cover a fixed hour. The canary is billed as custom metrics on Datadog (50 series by default).

Trace-ID sets and log fingerprints are in the spec's Step 0 list; they need a trace and log query client per vendor and come after M3.

The lab gate: an overlay (`lab/collector/overlay-loss.yaml`) drops a share of one metric on the open branch with a `filter` processor; `opsmk parity ingest` must fail the top-N and counter checks while the canary on the untouched side passes. A second Prometheus stands in for the vendor so both sides are queryable without a vendor account.

## Alert parity

The comparison (`parity.CompareFirings`) exists from M0. M3 wires the inputs:

- **New firings**: the rule's expression evaluated with `query_range` at the evaluation step over the window. Ranges over 10,000 steps (the default 14 days at 1 minute is 20,161) are split into consecutive requests on the same step grid, because Prometheus refuses more than 11,000 points per series. As in Prometheus, each label set is its own alert instance: it fires once it has returned a value for the rule's `for:`, until the first step without one. The rule-level view merges the instances' firings, so two hosts each active for less than `for:` never make a firing between them.
- **Old firings**: Datadog monitor events from `GET /api/v2/events` (`filter[query]=@monitor.id:<id>`, `filter[from]`/`filter[to]` in milliseconds, cursor paging), reading each event's `attributes.timestamp` and `attributes.status`: `error` (or `warn` when the rule is the warning level) opens a firing, `ok` closes it. Events are split by monitor group (`host:a,env:prod` becomes `{env="prod",host="a"}`, tag names as the translator writes them). Each group's state before the window comes from its last event in the 7 days before it: a group already in alert fires from the window start, and without such an event a first `ok` in the window means it was. A firing still open is closed at the window end. A multi-alert is compared group by group (`parity.CompareGroups`): a firing for one host never matches a firing for another, and groups that fired on one side only are listed as missing or extra. A monitor with no events in the window or the lookback has an unknown state, so the alert is unproven rather than failed when the new rule fires. The v1 events list is not used: it has no monitor id and returns at most 1,000 events. The filter syntax is not spelled out in Datadog's reference and is checked against the lab account before RC.
- Known-answer tests: fixture firing histories with hand-computed verdicts, including drift at the 5-minute edge, the 10% extra edge, and never-fired (unproven).

## Tests for unproven alerts

An alert that never fired on either side is unproven. `opsmk parity alerts --tests DIR` writes `DIR/unproven-alerts.test.yaml`, one test group per rule, built so it checks the rule fires when its condition holds and not before (`internal/parity/promtest`):

1. The expression must be a comparison with a number (`expr > 4`); equality thresholds are not driven. Every vector selector gets an input series carrying its matchers' values (a regex matcher's first plain alternative; a negative matcher `opsmk-test` if it allows it) and every grouping label. A series selected twice (for example with an offset) gets one input.
2. The input has a quiet phase and an active phase, each at least 30 minutes and longer than the expression's lookback (ranges, subquery ranges, offsets and the 5-minute lookback, plus `for:`). The first selector drives the condition: a gauge steps from 0 to 10 times the scale (reversed for `<`), a counter goes from flat to rising; the others hold steady. Samples are 15 seconds apart, because range selectors are left-open and `rate(x[1m])` over samples a minute apart returns nothing.
3. Scales from 0.05 to 1000 times the threshold are tried until the condition goes from false to true. The expression is evaluated in process with the Prometheus engine (one range query); the test asserts no alert 3 minutes before the last quiet minute and the alert, with the engine's labels plus the rule's and the rendered annotations, 3 minutes past the point it fires (after `for:`). The margins keep assertions off the threshold edge, where the engine and promtool could disagree.
4. Lookbacks over 24 hours (week-over-week comparisons) and rules no input drives get no test; the output names each with its reason and the alert stays unproven.

Gate: the generated files pass `promtool test rules` (`PROMTOOL=/path/to/promtool make promtool-test`). On the 284-rule corpus: 273 tests, all pass; 5 skipped for week-long lookbacks, 6 because no input tried drives them.

## Panel parity

For each translated panel target, both sides are queried for the same window and step (default 1 hour at 1 minute). Datadog label names are renamed as the translator names them (`k8s-pod` becomes `k8s_pod`), then series are paired by label set; a series on one side only is reported. A single series on each side pairs regardless of labels only when one of them is unlabelled (an aggregate without grouping); two different label sets never pair. Dashboards marked `retire` by `opsmk prune` are not migrated and are skipped. A template variable's default is escaped for the regex and for the quoted PromQL string.

For each pair, points are aligned on the step grid. A point compares only when both sides have it. Relative difference per point: `|a - b| / max(|a|, |b|)`, and 0 when both are 0.

| Measure | Pass rule (default) |
|---|---|
| Median relative difference over all compared points of the panel | under 5% (spec) |
| Coverage: compared points / points on the reference side | at least 90%; below that the panel is `unproven`, not failed |
| Unpaired series | at most 10% of the reference side's series; more is a failure |

Known tolerated differences are documented, not hidden: Datadog rolls up to clock-aligned buckets and PromQL does not (ROLLUP_ALIGNMENT), so step-aligned windows are used; cumulative-to-delta loses min and max (ADR 0003), so `min`/`max` rollups of converted histograms are excluded with a note.

## Output

`opsmk parity ingest|alerts|panels` print a summary and write JSON (`opsmk.dev/parity/v1alpha1`) with every check's status and numbers, for `opsmk check` (M4) and the report. `opsmk parity alerts --html FILE` also writes the alert report as one offline HTML page (`internal/report`, golden-file tested): failures first, then unproven, then passes.
