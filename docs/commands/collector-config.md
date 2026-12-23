# opsmk collector-config

Writes the gateway OpenTelemetry Collector configuration for a dual-write window: one intake per signal, then one pipeline, exporter and persistent queue per backend. Delta conversion runs on the vendor branch, or cumulative conversion on the open branch when your SDKs send delta.

```bash
opsmk collector-config -i snapshot.json -o collector
otelcol-contrib validate --config=collector/gateway.yaml
```

| Flag | Default | Meaning |
|---|---|---|
| `-o, --out` | `collector` | Output directory |
| `-i, --input` | none | Snapshot: take the vendor and signals from it |
| `--vendor` | the snapshot's | Current backend: `datadog`, `newrelic`, `dynatrace` or `otlp`. A Dynatrace snapshot from `opsmk extract --source dynatrace` works as `-i`: this command needs only the vendor and the signals. |
| `--signals` | from `-i`, else all | `metrics`, `logs`, `traces` |
| `--input-temporality` | `cumulative` | What the SDKs send: `cumulative` or `delta` |
| `--load-balancer` | none | DNS name of the gateway tier. Also writes `loadbalancer.yaml`. |
| `--tier-tls` | `tls` | Transport between the load balancer and gateways: `tls` or `insecure` |
| `--queue-dir` | `/var/lib/otelcol` | Directory for the persistent queues |

Endpoints and keys are `${env:...}` references. `collector.env.example` lists their names. opsmk never writes a key into the config. See the [dual-write guide](../guides/dual-write-and-parity.md).
