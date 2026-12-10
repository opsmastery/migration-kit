# Design: Datadog SLOs to OpenSLO

Status: accepted, 2026-12-09. Scope: the RC item "SLOs to OpenSLO" (the spec lists SLOs in the MVP; the RC includes them).

## Goal

`opsmk translate` writes one OpenSLO v1 file per Datadog metric SLO and time window. Each file is valid under `oslo validate`, and the SLO is graded and noted like any other asset. Monitor-based and time-slice SLOs are graded manual and get no file.

## Why OpenSLO v1, and what it is not

- The spec names OpenSLO as the SLO target. v1 is the current stable version. `oslo` v0.13.0 validates it with the official OpenSLO Go SDK; it installs with `go install` and is pure Go, so CI can run it like promtool.
- Sloth reads only OpenSLO v1alpha, and Pyrra uses its own resource. Compiling the files into burn-rate rules is therefore **not** part of this change. It is a later task, either through a Sloth spec writer or through our own burn-rate rules.
- SLO parity (error-budget consumption within one percentage point, spec "Parity") is also later.

## Mapping

| Datadog | OpenSLO v1 |
|---|---|
| `type: metric` with `query.numerator` and `query.denominator` | `kind: SLO`, inline `indicator` with a `ratioMetric` |
| numerator `T - B`, where `T` is the denominator (same text, ignoring white space) | `bad: B`, `total: T` |
| any other numerator `G` | `good: G`, `total: T` |
| one entry in `thresholds`, `timeframe` 7d, 30d or 90d | one file, `timeWindow: [{duration: <timeframe>, isRolling: true}]` |
| `target` (percent) | objective `target` as a fraction (99.9 → 0.999) |
| `warning` (percent) | a second objective, `displayName: warning` |
| `timeframe: custom`, or no thresholds | manual, no file |
| `type: monitor` or `time_slice` | manual, no file (the reader already notes it) |
| tag `service:<name>` | `spec.service` |
| no `service` tag, but every metric in the total filters on one `service:<name>` | `spec.service: <name>` |
| neither | `spec.service: unknown`, note SLO_SERVICE_UNKNOWN |
| name, id, URL | `metadata.displayName`, and `spec.description` naming the source |

`budgetingMethod` is `Occurrences`: a Datadog metric SLO counts good events over total events.

File and resource name: `opsmk-datadog-<slo id>-<timeframe>`, lower case, with any character other than a-z, 0-9 and `-` written as `-`, at most 63 characters (the id part is cut, never the timeframe). When the id has to be changed to fit, an 8-character hash of the full id is added before the timeframe, so different ids keep different names; a plain Datadog id (lower-case hex) is used as it is. The file is `openslo/<name>.yaml`. Should two SLOs still map to one file, the later in id order is manual (SLO_FILE_COLLISION) and nothing is overwritten. A timeframe listed twice keeps its first target (SLO_TIMEFRAME_REPEATED). `metadata.displayName` is the title and window within OpenSLO's 63 characters.

## Queries

Each query goes through the PromQL writer's own path (parse, mapping packs, tag renames, notes), the same as a dashboard panel query. A Datadog SLO query is `sum:metric{scope}.as_count()`, which the writer turns into `sum(rate(metric{...}[4m]) * 60)`: events per step (the rate over at least four samples, times the step; docs/design/counter-range.md), not a cumulative counter. So `ratioMetric.counter` is `false`. A tool that evaluates the SLO sums these per-step counts over the window. If it queries at a step other than 1m, both counts scale by the same factor, so the ratio, which is all an SLO uses, stays right. Counter resets are handled by `rate()`. `T - B` also stays meaningful, which it would not as a difference of raw counters.

Grade: approximate at best, with note SLO_RATIO_FROM_INCREASE explaining the above, plus every note the writer added for the queries. If either query has no safe translation, the SLO is manual (SLO_QUERY_UNTRANSLATED) and no file is written for it.

## Pipeline changes

- `internal/target/openslo`: `Translate(a ir.Asset, opts prometheus.Options) (Result, error)`, where `Result` holds the graded asset and zero or more files (name, YAML). It reads the thresholds from the asset's raw Datadog JSON, as the rule writer does for monitors.
- `translate.Run` translates SLOs, adds them to the report, and returns the files; SLOs are no longer "skipped". A snapshot with only SLOs is valid.
- `opsmk translate` writes `openslo/*.yaml`. The folder joins the generated folders, so the manifest covers it (stale files are removed, foreign files refused).
- `opsmk assess` counts translated SLOs as review work, not rebuild work. Manual SLOs stay "rebuild".
- The unmapped-metric list includes SLO queries.

## Checks

- Unit tests in `internal/target/openslo`.
- Conformance: `conformance/datadog-openslo/`, one YAML case per shape. Each case holds the source SLO and the expected files, written by hand. The runner also runs `oslo validate` on the expected and actual files when `OSLO` is set.
- CI: `make slo-check` builds the synthetic and estate corpora and runs `oslo validate` on every generated file.
