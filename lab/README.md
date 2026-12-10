# Lab

A compose stack for developing and demonstrating dual-write: a gateway Collector with the branching configuration (ADR 0003), synthetic load, and an open backend. The vendor branch goes to the Collector's `debug` exporter until a vendor trial account is wired in.

```
telemetrygen (metrics, logs, traces) --> gateway Collector --+--> open branch   --> Prometheus or Mimir, Loki, Tempo --> Grafana
                                                             +--> vendor branch --> debug exporter (stand-in)
```

Everything the lab sends is tagged `service.namespace=opsmk-lab` (metric job label `opsmk-lab/<service>`), so it can share a backend with other data.

## Run it

```bash
make lab-up        # validate the gateway config, then start the stack
make lab-verify    # the M0 gate: lab data is visible through Grafana's data sources
make lab-down
```

Settings come from an env file in `lab/`, chosen with `LAB_ENV` (default `env.example`). Copy `env.example` to `lab/.env.<name>` (gitignored) for your own setups: `make lab-up LAB_ENV=.env.mini`.

## Modes

- `LAB_MODE=local` (default): the lab starts its own Prometheus (OTLP receiver on), Loki, Tempo and Grafana. Grafana is on `127.0.0.1:13000` (admin/admin), Prometheus on `127.0.0.1:19090`.
- `LAB_MODE=external`: send the open branch to an existing stack. Set `BACKEND_NETWORK` to that stack's compose network; the gateway and the verify tool join it and reach its services by name. Set the `OPEN_*_ENDPOINT` values and Grafana data source UIDs to match. If it has no trace store, set `GATEWAY_OVERLAY=overlay-no-traces.yaml`.

With `LAB_HOST` set, `lab.sh` copies `lab/` to that host with rsync and runs compose there over SSH. Docker Compose, `docker-compose` (including against Podman's socket) and `podman compose` all work.

## Files

| Path | What |
|---|---|
| `compose.yaml` | gateway, load generators, `validate` and `verify` tools |
| `compose.backends.yaml` | own backends (local mode) |
| `compose.external.yaml` | joins an existing backend network (external mode) |
| `collector/gateway.yaml` | one intake and one branch per backend, per signal |
| `collector/overlay-*.yaml` | overlays merged after `gateway.yaml` |
| `scripts/verify.sh` | queries Grafana's data source proxy for the lab's metrics, logs and traces |

Gateway OTLP is on `127.0.0.1:14317` (gRPC) and `14318` (HTTP), and its own metrics, including per-branch `otelcol_exporter_sent_*` counts, are on `127.0.0.1:18888`.

## Not yet

- The OpenTelemetry demo application. Load is `telemetrygen` for now; the full demo needs about 6 GB of memory. To use it, point the demo's `OTEL_EXPORTER_OTLP_ENDPOINT` at the gateway.
- Persistent queues and the failure-injection test (blackhole one branch, assert the other keeps receiving) are the next M0 task.
- Perses is not in the local backends yet.

## Seeding a lab Datadog account

`lab/ddseed` creates synthetic monitors, dashboards and SLOs in a lab Datadog account, so `opsmk extract` and `translate` can run against the real API at a realistic size. See [ddseed/README.md](ddseed/README.md).
