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
| `backends/prometheus-vendor.yml`, service `prometheus-vendor` (`127.0.0.1:19091`) | a second Prometheus that stands in for the vendor in parity runs |
| `collector/overlay-parity.yaml`, `env.parity` | the vendor metrics branch writes to `prometheus-vendor` |
| `collector/overlay-parity-loss.yaml`, `env.parity-loss` | the same, plus a filter on the open branch that drops 10 of every 50 canary series |
| `scripts/parity-gate.sh` | the M3 ingest gate: the clean run must pass, the loss run must fail; restores `env.example` after |
| `collector/overlay-datadog.yaml`, `env.datadog` | the vendor metrics branch writes to Datadog; the key comes from the shell (`DD_API_KEY`), never a file |
| `scripts/datadog-canary.sh` | live ingest parity against Datadog: canary through the gateway, counted on the lab Prometheus and on Datadog; restores `env.example` after |
| `scripts/failure-injection.sh` | the M0 gate: stops each backend in turn; the other must keep its rate, and the stopped one must be replayed from the queue; restores `env.example` after |

Gateway OTLP is on `127.0.0.1:14317` (gRPC) and `14318` (HTTP), and its own metrics, including per-branch `otelcol_exporter_sent_*` counts, are on `127.0.0.1:18888`.

## Parity gate

```sh
make lab-up
lab/scripts/parity-gate.sh
```

It runs `opsmk parity ingest` twice, with a canary written through the gateway: once with `env.parity` (expect PASS) and once with `env.parity-loss` (expect FAIL on canary, exporter counters and top-N). Passed on 2026-12-09.

## Datadog canary

```sh
export DATADOG_API_KEY=... DATADOG_APP_KEY=...   # the app key needs timeseries_query
make lab-up
lab/scripts/datadog-canary.sh
```

It checks the API key, switches the gateway's vendor metrics branch to Datadog, writes a canary of 10 series for 5 minutes, waits 3 minutes for Datadog to index it, and runs `opsmk parity ingest --vendor datadog`. The canary and exporter-counter checks must pass; top-N is unproven on Datadog. The canary is billed as custom metrics (`CANARY_SERIES`, default 10).

## Failure-injection gate

```sh
make lab-up
lab/scripts/failure-injection.sh
```

With `env.parity`, it stops the vendor stand-in for 3 minutes, then the open Prometheus. During each outage the other backend must keep at least 90% of its baseline sample rate, and the gateway's failed or queued count for the stopped exporter must rise during the outage. After a restart, the stopped backend must hold at least 90% of the outage window's samples, which the sending queue replays. Every OTLP exporter in the gateway has a queue in `file_storage/queue`, with retries for up to 15 minutes and room for 5,000 batches (about 40 minutes at the lab's rate). In the lab the queue directory is a tmpfs: it survives backend outages, not a gateway restart. Lab data reaches Prometheus in bursts (the newest sample is normally up to about 50 seconds old), so every count stops 60 seconds before the time of the query. Passed on 2026-12-10: each surviving side kept its baseline rate (210 of 210 samples on each side), and each outage was replayed in full (360 of 360).

## Not yet

- The OpenTelemetry demo application. Load is `telemetrygen` for now; the full demo needs about 6 GB of memory. To use it, point the demo's `OTEL_EXPORTER_OTLP_ENDPOINT` at the gateway.
- Perses is not in the local backends yet.

## Seeding a lab Datadog account

`lab/mockdd` serves a mock Datadog API on loopback over https, holding the synthetic estate in `testdata/datadog/estate` (monitors, dashboards, SLOs and monitor events), so `opsmk extract` and `opsmk parity alerts` run with no Datadog account. It writes a throwaway CA to `.mockdd/ca.pem` and takes fixed test keys:

```bash
go run ./lab/mockdd -dir .mockdd &
export DATADOG_API_KEY=mockdd-api-key-not-a-secret DATADOG_APP_KEY=mockdd-app-key-not-a-secret
opsmk extract --api-url https://127.0.0.1:8443 --ca-file .mockdd/ca.pem -o snapshot.json
```

It answers GET only, refuses any other key, and returns no series for metric queries. It is a test tool, not part of the release.

`lab/mockdt` does the same for Dynatrace: a mock of the platform API on loopback over https, holding the scrubbed answers of a trial tenant in `testdata/dynatrace/platform` (one anomaly detector, one SLO, the document list, and the content of the tenant's own Dashboard and Notebook), so `opsmk extract --source dynatrace` runs with no tenant. It writes a throwaway CA to `.mockdt/ca.pem` and takes one fixed test token:

```bash
go run ./lab/mockdt -dir .mockdt &
export DT_ENVIRONMENT=abc12345 DT_PLATFORM_TOKEN=mockdt-platform-token-not-a-secret
opsmk extract --source dynatrace --api-url https://127.0.0.1:8444 --ca-file .mockdt/ca.pem -o snapshot.json
```

It answers GET only and refuses any other token. It serves the four endpoints the reader uses and nothing else: no query API, no classic API. Its refusals are its own words, since no refusal of these endpoints was recorded from a tenant.

`lab/ddseed` creates synthetic monitors, dashboards and SLOs in a lab Datadog account, so `opsmk extract` and `translate` can run against the real API at a realistic size. See [ddseed/README.md](ddseed/README.md).
