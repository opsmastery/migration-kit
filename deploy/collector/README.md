# Collector reference configurations

Dual-write recipes for the verification window. See `docs/ARCHITECTURE.md` and ADR 0003.

- `fanout-branching.yaml`: one intake pipeline, one pipeline and queue per backend.

`opsmk collector-config` generates this shape for a given vendor, signal set and input temporality, with an optional load-balancing tier (`docs/design/collector-config.md`). `make collector-validate` checks every combination with `otelcol validate`.
