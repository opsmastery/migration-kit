# Collector reference configurations

Dual-write recipes for the verification window. See `docs/ARCHITECTURE.md` and ADR 0003.

- `fanout-branching.yaml`: one intake pipeline, one pipeline and queue per backend.

`opsmk collector-config` (planned, M4) will generate these from an estate inventory.
