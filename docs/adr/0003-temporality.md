# 0003. Cumulative on the wire, delta at the edge

Status: accepted, 2026-12-02

## Context

One telemetry stream must feed backends with different needs. Prometheus and Mimir need cumulative metrics. Dynatrace ingests delta only and drops cumulative counters and histograms. Datadog and New Relic prefer delta and accept cumulative with caveats (Datadog loses the first point and min/max for cumulative histograms and needs all points of a series on one instance).

## Decision

SDKs emit cumulative, which is resilient to dropped points. The vendor branch of the Collector converts to delta for delta-only or delta-preferred backends, in a gateway tier that routes each series to one instance. Min and max are lost in that conversion and the report says so.

## Consequences

- Delta-only backends need a stateful processor; the gateway tier and series-consistent routing are part of the reference configuration.
- If an estate already emits delta, the open branch needs the opposite conversion; `opsmk collector-config` generates either.
- Parity checks must tolerate the documented loss (min/max) and report it.
