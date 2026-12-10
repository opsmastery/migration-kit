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
- Every entry lists at least one source, every source id it uses exists in `metadata.sources`, and every source has a URL.

### Canonical form

`mapping.Marshal` writes a pack in canonical form: metrics sorted by `from`, and defaults (`scale: 1`, `monotonic: false`, empty lists and maps) left out. A test checks that every shipped pack survives `Load → Marshal → Load` unchanged and that a second `Marshal` gives the same bytes.

## How it is used

- `mapping.Load(os.DirFS(root), "mappings")` loads every pack and returns a `*Set`.
- `Set.Lookup(vendor, name)` finds an entry. `Entry.PrometheusName(strategy)` gives the name a Prometheus backend stores, using Prometheus's own `otlptranslator`. For example, `system.network.io` with unit `By`, a monotonic sum, becomes `system_network_io_bytes_total`.
- `Set.Unmapped(snapshot)` lists every vendor metric name the snapshot's queries use that has no entry (`unmapped`), or whose entry needs a transform the writer can't apply yet (`needs_transform`). That makes it a to-do list for a migration.
- `Set.Namer(vendor, strategy, fallback)` adapts a set to the PromQL writer's `NameMapper`.
- The packs in this folder are embedded in the binary (package `mappings`), so `opsmk translate` uses them by default. `--mappings DIR` replaces them with your own packs (copy this folder and edit it); `--no-mappings` uses none. A test fails if a pack on disk is not embedded.

### Why most entries are not "simple"

`Entry.Simple()` is true only when the name is the *only* change:
- `scale` is 1;
- there is no `where`;
- there are no attribute renames, per-metric or pack-wide;
- the types are compatible: vendor gauge to OTel gauge or non-monotonic sum;
- the vendor metric is not a count or rate. A vendor count or rate maps to an OTel monotonic sum, which is compatible, but a bare Datadog query on it returns the per-interval count or per-second rate while the OTel metric is a cumulative counter. A bare selector on the new name would read the counter's running total, so the query needs `increase()` (count) or `rate()` (rate). The writer adds those only when the source query asks for them (`.as_count()`, `.as_rate()`), so count and rate entries stay non-simple, listed as `needs_transform` with the conversion, until the writer can rewrite bare queries.

The writer adapter reports `mapped=true` **only for simple entries**. For every other entry it returns the fallback's sanitised vendor name with `mapped=false`, so the writer still adds `METRIC_NAME_UNMAPPED`.

The writer can't yet rescale thresholds, add `where` matchers or rename labels. If it were told such a name was mapped, it would emit a rule that looks right and means something else. A Datadog CPU monitor `> 80` (percent) compared against OTel's 0–1 ratio would never fire. A disk read-bytes alert without the `direction="read"` matcher would silently add reads and writes together. Pack-wide renames count too: when a name is mapped, the writer stops noting that tag names were assumed to match, so a query grouped by `host` would quietly lose its grouping on a backend that stores `host_name`.

Expect most host entries to need a transform. Applying `scale`, `where` and renames in the writer is the follow-up, and it changes how grading works.

## Adding entries

Check every entry against a published source before adding it: the OTel scraper's `metadata.yaml` for the OTel name, type, unit and attribute values, and the vendor's metric documentation for the vendor name, type and unit. Pin source URLs to a commit where you can. If you can't confirm a name, type or unit, leave the entry out. A wrong mapping is worse than a missing one.
