// Package mapping loads mapping packs (vendor metric name to OpenTelemetry
// name, with unit transforms and the Prometheus translation strategy) from
// the mappings directory, so translated queries point at metrics the
// Collector actually produces. Milestone M1.
//
// This package implements the metric-name mapping pack format and first pack.
package mapping

// The mapping pack format is defined in docs/SPEC.md:
// 
// Packs are YAML files under mappings/<vendor>/. Use exactly this shape;
// any change to it needs a reason in your report.
//
// apiVersion: opsmk.dev/mapping/v1alpha1
// kind: MappingPack
// metadata:
//   name: datadog-host            # unique across all packs
//   vendor: datadog
//   description: Datadog Agent host metrics to OpenTelemetry hostmetrics receiver
//   sources:                      # where the names were checked
//     - id: otel-hostmetrics
//       title: OpenTelemetry Collector hostmetrics receiver metadata
//       url: https://...
// attributes:                     # pack-wide tag → attribute renames
//   - from: host
//     to: host.name
// metrics:
//   - from: system.cpu.user       # vendor metric name
//     from_type: gauge            # vendor type: gauge | count | rate | distribution
//     to: system.cpu.utilization  # OTel metric name
//     to_type: gauge              # gauge | sum | histogram
//     monotonic: false            # only meaningful for sum
//     unit: "1"                   # OTel (UCUM) unit of the target metric
//     scale: 0.01                 # target = vendor value × scale; default 1
//     where:                      # extra attributes selecting the split, optional
//       cpu.mode: user
//     attributes:                 # per-metric renames, optional, override pack-wide
//       - from: cpu
//         to: cpu
//     source: otel-hostmetrics    # id from metadata.sources; required
//     note: Datadog reports percent; OTel reports a 0–1 ratio.   # optional