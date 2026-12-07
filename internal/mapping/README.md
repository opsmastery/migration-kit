# Mapping Package

This package implements the metric-name mapping pack format and functionality for converting Datadog metrics to OpenTelemetry metrics.

## Format

Mapping packs are YAML files that define how Datadog metrics map to OpenTelemetry metrics. The structure is:

```yaml
apiVersion: opsmk.dev/mapping/v1alpha1
kind: MappingPack
metadata:
  name: datadog-host            # unique across all packs
  vendor: datadog
  description: Datadog Agent host metrics to OpenTelemetry hostmetrics receiver
  sources:                      # where the names were checked
    - id: otel-hostmetrics
      title: OpenTelemetry Collector hostmetrics receiver metadata
      url: https://...
attributes:                     # pack-wide tag → attribute renames
  - from: host
    to: host.name
metrics:
  - from: system.cpu.user       # vendor metric name
    from_type: gauge            # vendor type: gauge | count | rate | distribution
    to: system.cpu.utilization  # OTel metric name
    to_type: gauge              # gauge | sum | histogram
    monotonic: false            # only meaningful for sum
    unit: "1"                   # OTel (UCUM) unit of the target metric
    scale: 0.01                 # target = vendor value × scale; default 1
    where:                      # extra attributes selecting the split, optional
      cpu.mode: user
    attributes:                 # per-metric renames, optional, override pack-wide
      - from: cpu
        to: cpu
    source: otel-hostmetrics    # id from metadata.sources; required
    note: Datadog reports percent; OTel reports a 0–1 ratio.   # optional
```

## Features

- Load mapping packs from YAML files
- Validate mapping pack structure and content
- Lookup mappings by vendor and metric name
- Simple vs complex entry detection
- Integration with Prometheus name translation
- Unmapped metric detection for reporting

## Usage

```go
// Load all mapping packs
set, err := mapping.Load(os.DirFS("mappings"), "mappings")
if err != nil {
    // handle error
}

// Lookup a specific metric
entry, found := set.Lookup("datadog", "system.cpu.user")
if found {
    // Use the mapping entry
}

// Get a name mapper for use with prometheus writer
namer := set.Namer("datadog", mapping.UnderscoreEscapingWithSuffixes)
```