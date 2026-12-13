# Design: the writer applies mapping transforms

Status: accepted, implemented with this change. Tier A (PLAN.md, "Carried forward from M1").

## Problem

A mapping pack entry says how a vendor metric becomes an OTel metric: a new name, a `scale`, `where` attribute values, attribute renames, and a type. Until now the PromQL writer could only use an entry whose name was the *only* change (`Entry.Simple()`). No host-pack entry qualifies: the pack-wide `host` to `host.name` rename alone rules every one out. So the packs produced a to-do list and no query used an OTel name. A migrated rule read `system_cpu_idle`, which an OTel-fed Prometheus does not have.

## What the writer does with an entry

The entry reaches the writer as an `ir.MetricMapping` (the shared type keeps `mapping` and the writer independent of each other). For each metric leaf the writer:

1. **Name.** Uses the Prometheus name for the OTel metric under the configured translation strategy (`Entry.PrometheusName`).
2. **`where`.** Adds an equality matcher for each attribute, using the Prometheus label name for the attribute under the strategy (`state="idle"`). A query filter on the same label with another value is a contradiction: manual.
3. **Renames.** A query tag with a rename (per-metric renames override pack-wide ones) uses the renamed attribute's label name, in filters and in `by` groupings. A tag with no rename keeps its sanitised name, with the note `TAG_NAME_UNMAPPED`, because nothing says the target has that label.
4. **Read.** When the OTel metric is a cumulative counter and the vendor value is a per-interval count or a per-second rate, the selector is read with `increase()` or `rate()` over the step (or the rollup interval), exactly as `.as_count()` and `.as_rate()` already are. The read comes from the type pair:
   - `from_type: count` to a monotonic sum: `increase`.
   - `from_type: rate` to a monotonic sum: `rate`.
   - `from_type: gauge` to a monotonic sum: only with an explicit `read: rate` in the entry. A Datadog gauge can hold a per-second rate (`system.net.bytes_rcvd`) or something else; the pack must say which, and validation requires it.
   On a known gauge, `.as_count()` and `.as_rate()` are no-ops in Datadog, so the writer drops them with a note instead of assuming a counter.
5. **Fold.** `fold: {device: sum}` names OTel attributes the vendor metric does not have, and how to collapse them so one OTel series matches one vendor series. Swap usage is per device in OTel and a host total in Datadog: the leaf becomes `sum without (device) (...)`, applied after the read and before the query's own aggregation. A query grouping by a folded attribute is manual. All fold attributes of one entry must use the same operation.
6. **Scale.** The value is converted back to the vendor's unit at the leaf: `OTel = vendor × scale`, so the leaf is divided by `scale` (written as `* 100` when `1/scale` is exact and shorter, as for `scale: 0.01`). Thresholds, warning levels and panel units then keep their meaning without being rewritten, and panel parity compares like with like. Every operation the writer emits above a leaf is linear or order-preserving in a positive constant (avg, sum, min, max, rate, increase, `*_over_time` except count), so dividing at the leaf equals dividing the result. `count_over_time` counts points, which a scale does not change, so it is not scaled.

## Notes and grades

Grades do not change: a translated query is still `approximate` until fixture evaluation earns `exact`. The notes become specific:

- `METRIC_MAPPED` replaces `METRIC_NAME_UNMAPPED` and `METRIC_TYPE_ASSUMED_GAUGE` for a mapped metric. Its message lists the pack and every transform applied, for review.
- `TAG_NAME_UNMAPPED`: a tag of a mapped metric with no rename.
- `RESOURCE_ATTRIBUTE_LABEL`: a filter or grouping uses a label that comes from a resource attribute (a rename marked `resource: true`, such as `host` to `host.name`). Prometheus keeps resource attributes in `target_info` unless `otlp.promote_resource_attributes` lists them, so the note names the setting.
- `COUNTER_ASSUMED` stays for counters the query asks for on unmapped metrics; a counter read that comes from the pack is stated in `METRIC_MAPPED` instead.
- `COUNTER_FUNCTION_ON_GAUGE`: `.as_rate()` or `.as_count()` on a known gauge was dropped (Datadog ignores them on gauges).
- `DERIV_ON_GAUGE`: `per_second()`, `per_minute()` or `per_hour()` on a known gauge became `deriv()` (times 60 or 3600), the per-second slope. `rate()` would assume a counter. Datadog takes the difference between consecutive points, so the two differ on noisy series.

## What stays manual or unmapped

An entry is used when every difference is one of the above. These remain listed as `needs_transform` in `unmapped-metrics.json` and the metric is written unmapped, as before:

- incompatible types without a defined read: a gauge to a monotonic sum without `read`, a count or rate to a gauge (a distribution to a histogram is applied since 2026-12-12, see [distributions.md](distributions.md));
- an entry whose fold attributes mix operations.

`Entry.Simple()` keeps its meaning (the name is the only change). `Entry.Blockers()` lists what the writer cannot apply; `Transforms()` lists, in words, what it applies.

## Parity

Renamed labels change how the two sides pair:

- **Panel parity** renames Datadog result labels with the target's own map (`PanelTarget.Labels`, tag to label), then falls back to `LabelName`.
- **Alert parity** reads the same map from the rule's `opsmk_labels` annotation (`host=host_name`, comma-separated, written only when a rename differs from plain sanitising) to turn a Datadog monitor group into the rule's label set.

## Pack format additions (`opsmk.dev/mapping/v1alpha1`)

- `read: rate` on a metric (only for a gauge to a monotonic sum, where it is required).
- `fold: {attribute: sum|avg|min|max}` on a metric.
- `resource: true` on a rename.

The host pack is updated: `read: rate` on its twelve per-second gauges, `fold: {device: sum}` on swap, and `resource: true` on `host` to `host.name`.

## Tests

- Conformance cases with `mappings: builtin` for each transform: where, scale (multiply and divide), renames in filters and groupings, counter reads from count, rate and gauge with `read`, fold, a contradiction (manual), a gauge with `.as_rate()`, and the resource-attribute note.
- The rule writer keeps vendor-unit thresholds; the synthetic and dashboard corpora rerun with the packs, and the promtool gates run on the result.
