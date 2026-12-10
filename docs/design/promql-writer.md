# Design: PromQL writer for Datadog monitors

Status: draft · Milestone M1 · Tier A · Package `internal/target/prometheus`

## Goal

Turn Datadog monitor assets into a Prometheus alerting-rule file, starting from the `ir.Expr` trees built by `lang.ParseDatadogQuery`. Each asset gets a grade and a plain-English note for every change in meaning. A monitor that cannot be translated safely is listed in the output for a person to handle; it is never guessed.

## API

```go
type NameMapper interface {
    MapMetric(datadogName string) (promName string, mapped bool)
}
type Options struct {
    Names NameMapper    // default: sanitise, mapped=false
    Step  time.Duration // subquery step and default range; default 1m
}
func Translate(expr *ir.Expr, opts Options) (promql string, notes []ir.Note, g ir.Grade, err error)
func WriteRules(assets []ir.Asset, opts Options) (Result, error)
type Result struct {
    RuleFile []byte     // YAML, one group "opsmk-datadog-monitors"
    Assets   []ir.Asset // every input asset, regraded, notes appended
    Manual   []ir.Asset // the subset graded manual
}
```

`Translate` returns `err` only when the writer itself is wrong: a nil tree, or output that fails the round-trip check. A construct it can't translate gives `g = manual`, an empty `promql` and a note.

## How expressions are built

The writer builds the upstream syntax tree (`promql/parser` node types) and prints it with `String()`; it never joins strings or uses regular expressions. The upstream printer does **not** add brackets for precedence: `(a - b) / 2` prints as `a - b / 2`. So:

1. The writer wraps a child binary expression in `ParenExpr` when its precedence is lower than its parent's, or equal to it on the right-hand side.
2. Round-trip check: the printed string is parsed again with `parser.ParseExpr`. Both trees are then rendered in a canonical form that puts every operation in brackets and ignores `ParenExpr`, and the two renderings must match. This catches precedence bugs that comparing the printed strings would miss.

The rule file is checked with `rulefmt.Parse` using legacy name validation.

## Mapping

Only queries with `Signal == metrics` and a parsed `Expr` are translated. **No translation is graded `exact` in this milestone**: `conformance/README.md` allows `exact` only for a query shape whose case passes when evaluated over fixture data, and that evaluation does not exist yet.

### Range functions are pushed down to the selector

In Datadog, `.as_count()`, `.as_rate()`, `.rollup()`, `per_*` and `diff` are written *after* the space aggregator, but they act on each series before it is aggregated. PromQL needs them on the raw selector, inside the aggregation. The writer therefore carries a pending range mode down the tree and applies it at the metric leaf:

| Pending at the leaf | PromQL | Note |
| --- | --- | --- |
| none | `m{...}`, read as a gauge | `METRIC_TYPE_ASSUMED_GAUGE` |
| as_rate / per_second | `rate(m[r])` | `COUNTER_ASSUMED` |
| as_count | `increase(m[r])` | `COUNTER_ASSUMED` |
| diff | `delta(m[r])` | `DIFF_AS_DELTA` |
| rollup(agg) on a gauge | `<agg>_over_time(m[r])` (avg, sum, min, max, count) | `ROLLUP_ALIGNMENT` |
| as_count + rollup(sum) | `increase(m[r])` | `COUNTER_ASSUMED`, `ROLLUP_ALIGNMENT` |
| as_rate + rollup(avg) | `rate(m[r])` | `COUNTER_ASSUMED`, `ROLLUP_ALIGNMENT` |
| any other combination | — | manual, `UNSUPPORTED_COMBINATION` |

`r` is the rollup's seconds when given, otherwise `Options.Step`. A pending mode may pass only through space aggregates and other method or offset nodes. If it reaches anything else, such as arithmetic or `abs`, the result is manual with `UNSUPPORTED_COMBINATION`, because a rate of a difference is not the same as a difference of rates for every function.

`per_minute` and `per_hour` are `rate(...) * 60` and `rate(...) * 3600`, applied outside the aggregation. Both are linear, so this is safe.

### Other nodes

| Datadog tree | PromQL | Grade and note |
| --- | --- | --- |
| metric name | `NameMapper`; the default replaces characters outside `[A-Za-z0-9_:]` with `_` | approximate, `METRIC_NAME_UNMAPPED` when `mapped=false`. Tag names are assumed to equal label names until the mapping pack exists; the message says so |
| counter range | `rate`, `increase`, `delta` and `deriv` read `max(step, 4 × --sample-interval)`; a count over a wider range becomes `rate(x[R]) * step_seconds` ([counter-range.md](counter-range.md)) | `COUNTER_RANGE_WIDENED` when the range is wider than the step |
| negated / wildcard tags | `!env:dev` becomes `env!="dev"`, several values `!~"a\|b"`; `host:web-*` becomes `host=~"web-.*"` | approximate, `TAG_EXCLUDED`, `TAG_WILDCARD` |
| forecast window, keyword argument | `max(next_1w):forecast(...)`, `interval='60m'` | manual, `FORECAST_WINDOW`, `KEYWORD_ARGUMENT` |
| mapped metric | `MetricMapper` (a mapping pack entry): name, `where` matchers, renames, counter read, fold and scale, as in [mapping-transforms.md](mapping-transforms.md) | approximate, `METRIC_MAPPED` listing the transforms; `TAG_NAME_UNMAPPED` for a tag with no rename; `RESOURCE_ATTRIBUTE_LABEL` for a label from a resource attribute; `COUNTER_FUNCTION_ON_GAUGE` when `.as_rate()`/`.as_count()` on a gauge is dropped; `DERIV_ON_GAUGE` when `per_second()` and friends on a gauge become `deriv()`. Renamed tags are recorded in the rule annotation `opsmk_labels` |
| tag filters `{k:v}` | `{k="v"}`, matchers sorted by key | names outside `[A-Za-z0-9_]` are sanitised: approximate, `LABEL_NAME_SANITISED` |
| `sum/avg/min/max` with `by {k}` | `sum by (k) (...)` | — |
| percentile aggregators `p50`…`p99` | — | manual, `UNSUPPORTED_FUNCTION` |
| bare metric with no aggregator | `avg(...)` | approximate, `DEFAULT_SPACE_AGG_AVG` |
| `.fill(...)` | dropped | approximate, `FILL_DROPPED` |
| `+ - * /` | the same operator, bracketed as above | vector on both sides with different group-by sets: manual, `VECTOR_MATCH_UNCLEAR` |
| `abs`, `clamp_min`, `clamp_max` | the PromQL functions of the same name | applied to a scalar: manual, `UNSUPPORTED_COMBINATION` |
| `hour_before`, `day_before`, `week_before`, `timeshift(q, -N)` | `offset 1h`, `offset 1d`, `offset 1w`, `offset Ns` on every selector below | `timeshift` with N ≥ 0: manual, `UNSUPPORTED_COMBINATION` |
| other known functions | — | manual, `UNSUPPORTED_FUNCTION` |
| comparison with a number | the same operator | a scalar on the left: manual, `UNSUPPORTED_COMBINATION` |

### Order of space and time aggregation

Datadog aggregates across series first, then over time (`avg(last_5m):sum:m{*}` is the 5-minute average of the summed series). PromQL's usual `sum(avg_over_time(m[5m]))` reverses the order, which changes the result for `min`/`max`, and for mixed functions such as avg over a sum. To keep Datadog's order, the writer uses a subquery:

```
<agg>_over_time((<space-aggregated inner>)[<window>:<step>])     # last → last_over_time
```

This is approximate, with `TIME_AGG_SUBQUERY`, because the step resamples the series. A cheaper rewrite for cases where the two orders are provably equal is left for later, and needs conformance evidence before it can be used.

## Grades and notes

- **Grade:** `grade.Worst` over approximate and any manual conditions. The asset's final grade is `Worst(reader grade, writer grade)`.
- **Notes:** the reader's notes are kept, and the writer's notes are appended. Duplicate (code, message) pairs are dropped. Every returned asset passes `ValidateGraded`.
- **Writer-only notes:**
  - `NOT_A_METRIC_QUERY`: the signal is not metrics, or the query wasn't parsed.
  - `NO_THRESHOLD`: the top-level query has no comparison.
  - `THRESHOLD_MISMATCH`: the raw critical value differs from the query's threshold.
  - `NO_DATA_ALERT_NOT_TRANSLATED`: `notify_no_data` is on.

## Output file

```yaml
# opsmk: generated from Datadog monitors. Review before use.
# MANUAL datadog monitor 123 "Disk anomalies": anomalies(avg:disk.used{*}, 'basic', 2) > 1
#   notes: UNSUPPORTED_FUNCTION
groups:
  - name: opsmk-datadog-monitors
    rules:
      - alert: High_CPU_42
        expr: avg_over_time((avg by (host) (system_cpu_user{env="prod"}))[5m:1m]) > 80
        labels: {severity: critical, opsmk_source: datadog, opsmk_source_id: "42", opsmk_grade: approximate}
        annotations: {summary: High CPU, opsmk_notes: "METRIC_NAME_UNMAPPED,..."}
```

- **Alert names:** the monitor name with runs of characters outside `[A-Za-z0-9_]` turned into one `_`, plus `_<id>`.
- **Warning threshold:** emits a second rule `<name>_warning` with `severity: warning`.
- **No `for:`, no `absent()`.**
- **No raw vendor JSON.** Only the original query text and note codes appear in comments.
- **Thresholds:** they are read from `asset.Raw` into a local struct with pointer fields, so "warning not set" is not confused with "warning = 0". This also keeps `target` independent of `source`, since the IR is the only thing that crosses package boundaries (ADR 0001).

## Conformance

The first case format is defined in `conformance/README.md`, with cases in `conformance/datadog-promql/*.yaml`, run by `go test ./conformance/...`. The test builds the asset the way the reader does: parse, set the signal from the monitor type, attach raw options. It then checks `expr`, the final grade and the writer's note codes, compared as a set. `fixture` and `expected_result` are optional fields reserved for fixture evaluation in M3.

## Out of scope

- Mapping-pack format, and mapping tag names.
- CLI wiring.
- Dashboards, SLOs and routes.
- Fixture evaluation and parity.
- `promtool test rules`.
- Rewrites that change the order of space and time aggregation.
