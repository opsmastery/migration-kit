# Design: distributions to histograms

Status: built, 2026-12-12. Tier A. Extends [mapping-transforms.md](mapping-transforms.md).

## Problem

A Datadog distribution (APM latency `trace.<span>`, custom distributions) is queried with percentile aggregators (`p99:`) or `avg`, `sum`, `min`, `max`. Its OTel counterpart is an explicit-bucket histogram, which Prometheus stores as three series: `<name>_bucket` (with `le`), `<name>_sum` and `<name>_count`. Until now a mapping from `distribution` to `histogram` was a blocker: the metric was written unmapped and listed as `needs_transform`.

## What the writer does

A mapping entry with `from_type: distribution` and `to_type: histogram` reaches the writer with `ir.MetricMapping.Histogram`. For a space aggregation of such a metric (and for a bare metric, which Datadog averages):

| Datadog | PromQL |
|---|---|
| `pNN:m{f} by {g}` | `histogram_quantile(0.NN, sum by (g, le) (rate(m_bucket{f}[r])))` |
| `avg:m{f} by {g}` | `sum by (g) (rate(m_sum{f}[r])) / sum by (g) (rate(m_count{f}[r]))` |
| `sum:m{f} by {g}` | `sum by (g) (increase(m_sum{f}[r]))`, the count-per-step form the writer already uses for counts |
| `min:`, `max:` | manual: a Prometheus histogram keeps neither |
| `.as_count()`, `.as_rate()`, `.rollup()` on it | manual |

`r` is the step, widened to at least four sample intervals (`COUNTER_RANGE_WIDENED`), as for any counter read. `where` matchers and renames apply to every series. `fold` is not needed: the aggregation sums every label it does not group by. The result, not each series, is converted to the vendor's unit with the entry's `scale` (the quantile and the mean scale linearly; bucket counts must not).

Notes: `HISTOGRAM_QUANTILE` (interpolation inside buckets; Datadog uses a sketch with 1% relative error, so the two agree only as far as the bucket bounds allow), `HISTOGRAM_AVERAGE`, and `METRIC_MAPPED` naming the series read.

## Not covered

- Native (exponential) histograms. The spanmetrics connector can emit them (`histogram.exponential`); the selector would then be the base name without `_bucket`. Not built.
- Percentiles other than two digits (`p99.9`): the Datadog query parser accepts only `p` and digits, and the writer only `p00` to `p99`.

## Shipped entries

None yet. The obvious first entry, Datadog's latency distribution `trace.<span>` to the spanmetrics `traces.span.metrics.duration` histogram, needs a scale, and no Datadog source we found states the distribution's unit (the spanmetrics connector's default unit is ms). Per `mappings/README.md`, an entry whose unit cannot be confirmed is left out. The conformance suite tests the path with a test-only pack (`conformance/testdata-packs/`), including a fixture where p99 is checked against values worked out by hand.
