# Run a dual-write window and prove parity

Translation says what the new assets should do. Parity proves they do it, on the same data, before anyone cuts over.

## 1. Dual-write

`opsmk collector-config` writes an OpenTelemetry Collector gateway config that sends every signal to both the current vendor and the open backend, each with its own persistent queue:

```bash
opsmk collector-config -i snapshot.json -o collector
otelcol-contrib validate --config=collector/gateway.yaml
```

Endpoints and keys are `${env:...}` references; `collector/collector.env.example` lists their names. Use `--input-temporality delta` when your SDKs send delta, and `--load-balancer <dns>` when you run more than one gateway, so each stream reaches the same one. Keep the window short (14 days is the target) and long enough to see each alert fire.

## 2. Ingest parity (step 0)

Before comparing alerts or panels, prove both backends hold the same data:

```bash
opsmk parity ingest --emit --open http://prometheus:9090 --vendor http://vendor-proxy:9090 \
  --gateway-metrics http://prometheus:9090 --json parity/ingest.json
```

It writes a canary through the gateway, then checks the canary on both sides, the gateway's per-branch exporter counters, the top-N series and the rejection counters. Alert and panel results only count after an ingest pass.

## 3. Alert parity

```bash
opsmk parity alerts --rules migration/prometheus/datadog-monitors.rules.yaml \
  --open http://prometheus:9090 --window 336h --json parity/alerts.json --html parity/alerts.html --tests parity/
```

Each rule is evaluated on the open backend and matched against its monitor's Datadog events. An alert passes when every old firing has a new one starting within 5 minutes, and extra new firings are at most 10% of the old ones. An alert that fired on neither side is unproven: `--tests` writes a promtool test for it instead.

`--html` writes a self-contained report page (no scripts, works offline): counts, then one row per rule with failures first, then unproven, then passes, and which unproven alerts got a test. Without `--open` it lists every rule as unproven.

## 4. Panel parity

```bash
opsmk parity panels -i snapshot.json --open http://prometheus:9090 --window 24h --json parity/panels.json
```

Every translated panel is queried on both sides for the same window. A panel passes when the median relative difference is under 5%. It is unproven below 90% coverage, and fails when more than 10% of the Datadog series have no partner.

## Reading results

Every check reports pass, fail or unproven, with the reason. Unproven is not a pass: it means there was not enough data to decide. Commit the JSON results under `parity/` in the migration repo, where `opsmk check` reads them.
