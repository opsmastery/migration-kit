# Design: `opsmk collector-config` (M4, Tier A)

Status: accepted, 2026-12-09. Implements ADR 0003 and the "Branching Collector" part of the spec.

## Goal

Generate the gateway Collector configuration for the dual-write window: one intake per signal, then one pipeline and persistent queue per backend, with the temporality each backend needs. The output must pass `otelcol validate` with the pinned contrib image (0.166.0, the lab's).

## Inputs

| Flag | Meaning | Default |
|---|---|---|
| `--vendor` | `datadog`, `newrelic`, `dynatrace` or `otlp` (any OTLP endpoint) | the snapshot's vendor, else required |
| `-i snapshot.json` | optional: signals are taken from the queries of the estate's assets | none |
| `--signals` | `metrics,logs,traces`; overrides the snapshot | from the snapshot, else all three |
| `--input-temporality` | what the SDKs send: `cumulative` or `delta` | `cumulative` |
| `--queue-dir` | where the persistent queues live | `/var/lib/otelcol` |
| `--load-balancer` | DNS name of the gateway tier: also write `loadbalancer.yaml` | none |
| `--tier-tls` | Transport between `loadbalancer.yaml` and the gateways, set on both tiers: `tls` or `insecure` | `tls` |
| `-o` | output directory | `collector` |

Secrets and endpoints are never values in the file: every one is a `${env:NAME}` reference, and the generator writes `collector.env.example` listing the names (no values).

## Output shape

`gateway.yaml`:

- `otlp` receiver (gRPC and HTTP), `memory_limiter` first in every intake pipeline.
- `<signal>/in` → `forward/<signal>-open` and `forward/<signal>-vendor` connectors → `<signal>/open` and `<signal>/vendor`, each with `batch` and its own exporter and `file_storage` queue. A slow backend fills only its own queue.
- `service.telemetry` exposes the Collector's own metrics on :8888, which `opsmk parity ingest --gateway-metrics` reads (exporter counters, refused points).
- `health_check` extension.

Exporters per backend:

| Backend | Exporter | Auth (env) |
|---|---|---|
| open | `otlphttp/<signal>-open` with per-signal endpoints (Mimir `/otlp/v1/metrics`, Loki `/otlp/v1/logs`, Tempo) | `OPEN_*_ENDPOINT`, optional `OPEN_AUTHORIZATION` header |
| datadog | `datadog` exporter (one, shared by the vendor pipelines) | `DD_API_KEY`, `DD_SITE` |
| newrelic | `otlphttp/vendor`, `https://otlp.nr-data.net` | `NEW_RELIC_LICENSE_KEY` (`api-key` header) |
| dynatrace | `otlphttp/vendor`, `${DT_ENDPOINT}/api/v2/otlp` | `DT_API_TOKEN` (`Authorization: Api-Token`) |
| otlp | `otlphttp/vendor` | `VENDOR_OTLP_ENDPOINT`, `VENDOR_OTLP_AUTHORIZATION` |

For Datadog with traces, the `datadog/connector` computes APM trace metrics from the vendor trace branch and feeds them into the vendor metrics branch, as Datadog's own Collector setup does; without it Datadog shows no APM statistics. These are derived metrics and differ from the agent's: the report grades panels on them approximate (spec, "Derived metrics").

## Temporality (ADR 0003)

| Input | Vendor branch | Open branch |
|---|---|---|
| cumulative | `cumulativetodelta` for datadog, newrelic, dynatrace; none for otlp | none |
| delta | none | `deltatocumulative` (Prometheus-compatible stores need cumulative) |

Both conversions are stateful: every point of a series must reach the same gateway instance. Hence `--load-balancer`: it writes `loadbalancer.yaml`, a first tier with the `loadbalancing` exporter, routing metrics by `streamID` and traces by `traceID` (so tail sampling, if added, sees whole traces), with a DNS resolver for the gateway tier. Logs need no affinity and go straight through with `otlp` exporter round-robin over the same DNS name. The two tiers' transports are generated together so they always match. With `--tier-tls tls` (the default), the gateway's OTLP receivers serve the certificate in `OTEL_GATEWAY_TLS_CERT_FILE`/`OTEL_GATEWAY_TLS_KEY_FILE`, and every load-balancer exporter verifies it against `OTEL_GATEWAY_TLS_CA_FILE`; the certificate must name the gateway DNS name. With `--tier-tls insecure` both sides are plaintext, for a network you trust. Without `--load-balancer` the gateway receivers are unchanged.

The comments in the file name what each conversion loses (histogram min and max in `cumulativetodelta`).

## Not generated

Tail sampling policies (estate-specific: the file marks where it goes, before the split, in the gateway), vendor agents (OneAgent, New Relic agents: these estates are parity-limited), and Kubernetes manifests.

## Tests

- Unit: every combination of vendor × signals × temporality × load balancer produces YAML that parses, has a pipeline per backend per signal, references only defined components, and contains no literal secret (only `${env:…}`).
- Golden: `datadog` all signals cumulative, `dynatrace` metrics delta.
- Gate: `make collector-validate` runs `otelcol validate` in the pinned contrib image on the whole matrix (needs Docker).
