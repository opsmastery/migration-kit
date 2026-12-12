# Mapping packs

A mapping pack maps a vendor's metric names to the OpenTelemetry metrics the Collector produces. For each metric it records the unit change, any attribute filter that picks one vendor metric out of a shared OTel metric, and attribute renames. `internal/mapping` loads and checks the packs, and works out the Prometheus name a backend stores for each OTel metric.

Packs are YAML files under `mappings/<vendor>/`. Every pack in this folder is loaded by a test, so CI rejects a broken one.

## Format (`opsmk.dev/mapping/v1alpha1`)

```yaml
apiVersion: opsmk.dev/mapping/v1alpha1
kind: MappingPack
metadata:
  name: datadog-host            # unique across all packs
  vendor: datadog               # the only vendor so far
  description: Datadog Agent host metrics to OpenTelemetry hostmetrics receiver
  sources:                      # where the names were checked; every source needs a URL
    - id: otel-cpu
      title: hostmetrics receiver, cpu scraper metadata.yaml
      url: https://github.com/...
attributes:                     # pack-wide tag → attribute renames, optional
  - from: host
    to: host.name
    resource: true              # a resource attribute: Prometheus keeps it as a label only if promoted
metrics:
  - from: system.cpu.user       # vendor metric name, unique within the pack
    from_type: gauge            # vendor type: gauge | count | rate | distribution
    to: system.cpu.utilization  # OTel metric name
    to_type: gauge              # gauge | sum | histogram
    monotonic: false            # only allowed with to_type: sum; default false
    unit: "1"                   # UCUM unit of the OTel metric, e.g. By, s, 1, {packets}
    scale: 0.01                 # OTel value = vendor value × scale; default 1
    where:                      # attribute values that pick this metric out, optional
      state: user
    attributes:                 # per-metric renames, optional; override pack-wide ones
      - from: core
        to: cpu
    read: rate                  # only for a gauge to a monotonic sum, where it is required:
                                # the gauge is the counter's per-second rate
    fold:                       # OTel attributes the vendor metric does not have, optional:
      cpu: avg                  # collapse them (sum | avg | min | max, one operation per entry)
    sources: [datadog-system, otel-cpu]   # ids from metadata.sources; at least one
    note: Datadog reports percent; OTel reports a 0–1 ratio.   # optional
```

### Rules

`Validate` reports every problem, not just the first.

- `apiVersion` and `kind` match exactly. `metadata.name` is set, and `metadata.vendor` is `datadog`.
- YAML is decoded strictly, so an unknown field is an error.
- `from` is unique within a pack. Two packs that map the same vendor and `from`, or that share a `metadata.name`, conflict when loaded together.
- `to`, `where` keys and attribute names use OTel naming: lowercase letters, digits, `_` and `.`, starting with a letter, with no empty segments.
- `from_type`, `to_type` and `unit` are in their allowed sets. `unit` is non-empty and may end in a UCUM annotation such as `{packets}`.
- `scale` is greater than 0. `monotonic: true` is only allowed with `to_type: sum`.
- `read` is only allowed, and is required, for `from_type: gauge` to a monotonic sum; its only value is `rate`. Count and rate sources imply `increase` and `rate`.
- `fold` keys use OTel naming, are not also `where` keys, and all use the same operation.
- Every entry lists at least one source, every source id it uses exists in `metadata.sources`, and every source has a URL.

### Canonical form

`mapping.Marshal` writes a pack in canonical form: metrics sorted by `from`, and defaults (`scale: 1`, `monotonic: false`, empty lists and maps) left out. A test checks that every shipped pack survives `Load → Marshal → Load` unchanged and that a second `Marshal` gives the same bytes.

## How it is used

- `mapping.Load(os.DirFS(root), "mappings")` loads every pack and returns a `*Set`.
- `Set.Lookup(vendor, name)` finds an entry. `Entry.PrometheusName(strategy)` gives the name a Prometheus backend stores, using Prometheus's own `otlptranslator`. For example, `system.network.io` with unit `By`, a monotonic sum, becomes `system_network_io_bytes_total`.
- `Set.Unmapped(snapshot)` lists every vendor metric name the snapshot's queries use that has no entry (`unmapped`), or whose entry needs something the writer can't apply (`needs_transform`, with `Entry.Blockers()`). That makes it a to-do list for a migration.
- `Set.Namer(vendor, strategy, fallback)` adapts a set to the PromQL writer: `Namer.MetricMapping(name)` gives the entry in the backend's names (`Entry.Mapping`), which the writer applies.
- The packs in this folder are embedded in the binary (package `mappings`), so `opsmk translate` uses them by default. `--mappings DIR` replaces them with your own packs (copy this folder and edit it); `--no-mappings` uses none. A test fails if a pack on disk is not embedded.

### What the writer applies

The PromQL writer applies an entry's transforms (design: [docs/design/mapping-transforms.md](../docs/design/mapping-transforms.md)):

- the OTel name, as the backend stores it under the translation strategy;
- `where` as label matchers (`state="user"`); a query filter that contradicts it is manual;
- renames in filters and groupings (`host` becomes `host_name`); a tag with no rename keeps its name, with the note `TAG_NAME_UNMAPPED`, and a resource-attribute label gets `RESOURCE_ATTRIBUTE_LABEL`, because Prometheus stores it as a label only when `otlp.promote_resource_attributes` lists it;
- counter reads: `increase()` for a count, `rate()` for a rate or a gauge with `read: rate`;
- `fold`, as `sum without (device) (...)` before the query's own aggregation;
- `scale`, by converting the value back to the vendor's unit at the leaf (`* 100` for `scale: 0.01`), so thresholds, warning levels and panel units keep their meaning.

A mapped metric gets the note `METRIC_MAPPED`, listing each transform, instead of `METRIC_NAME_UNMAPPED`. Grades do not change: a translated query is `approximate` until fixture evaluation earns `exact`.

- a distribution to a histogram: percentiles become `histogram_quantile` over `_bucket`, avg the `_sum` rate over the `_count` rate, sum the `_sum` increase; min and max are manual ([design](../docs/design/distributions.md)).

What the writer cannot apply stays unmapped and is listed as `needs_transform`: a count or rate to a gauge, a distribution to anything but a histogram, and a gauge to a monotonic sum without `read`. `Entry.Simple()` still means the name is the only change; nothing depends on it for writing any more.

## Adding entries

Check every entry against a published source before adding it: the OTel scraper's `metadata.yaml` for the OTel name, type, unit and attribute values, and the vendor's metric documentation for the vendor name, type and unit. Pin source URLs to a commit where you can. If you can't confirm a name, type or unit, leave the entry out. A wrong mapping is worse than a missing one.
