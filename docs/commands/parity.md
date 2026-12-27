# opsmk parity

Checks that migrated assets behave like the originals. Every check reports pass, fail or unproven, with the reason. Unproven is not a pass: it means there was not enough data to decide. On a Dynatrace snapshot a check can also report limited, which is not a pass either (see [Dynatrace](#dynatrace)).

| Subcommand | Does |
|---|---|
| `opsmk parity ingest` | Step 0: prove both backends hold the same data |
| `opsmk parity alerts` | Compare old and new alert firings over a window |
| `opsmk parity panels` | Compare dashboard panel series on both backends |
| `opsmk parity slo` | Not built yet |

Run ingest first. Alert and panel results only count after an ingest pass.

## parity ingest

```bash
opsmk parity ingest --emit --open http://prometheus:9090 --vendor http://vendor-proxy:9090 \
  --gateway-metrics http://prometheus:9090 --json parity/ingest.json
```

Checks a canary on both sides, the gateway's per-branch exporter counters, the top-N series, and the rejection counters. With `--emit` it writes a canary through the gateway's OTLP/HTTP intake (`--otlp`, default `http://127.0.0.1:14318`) for `--window` (10 minutes), waits `--settle` (2 minutes), then checks. Every request is a read except the canary writes.

`--vendor datadog` reads the vendor side from Datadog itself, with the same keys, `DD_SITE`, `--api-url` and `--ca-file` as [extract](extract.md) (the key needs `timeseries_query`). The canary is then counted on Datadog per whole minute of the window. The top-N check is unproven on Datadog: its query API gives no per-window series count per metric. With `--emit`, the canary is 50 custom-metric series by default (`--canary-series`), which a Datadog plan may bill.

Other flags: `--canary-interval` (10s), `--canary-series` (50), `--namespace` (`opsmk-lab`), `--run`, `--exporters`, `--match`, `--json`.

## parity alerts

```bash
opsmk parity alerts --rules migration/prometheus/datadog-monitors.rules.yaml \
  --open http://prometheus:9090 --window 336h \
  --json parity/alerts.json --html parity/alerts.html --tests parity/
```

Evaluates each rule on the open backend (`--open`) and matches its firings with the Datadog monitor's events, by the rule's `opsmk_source_id` label. Needs `DATADOG_API_KEY`, `DATADOG_APP_KEY` with `events_read`, and `DD_SITE`. An alert passes when every old firing has a new one starting within 5 minutes, and new firings with no match are at most 10% of the old ones. An alert that fired on neither side is unproven.

`--tests DIR` writes a promtool test file for the unproven alerts, or for every rule when `--open` is not given, which needs no network. `--html FILE` writes a self-contained report with no scripts. Window flags: `--window` (336h), `--from`, `--to` (RFC 3339), `--step` (1m). `--api-url` and `--ca-file` work as in [extract](extract.md).

## parity panels

```bash
opsmk parity panels -i snapshot.json --open http://prometheus:9090 --window 24h --json parity/panels.json
```

Queries every translated panel on both sides for the same window. Needs a key with `timeseries_query`. A panel passes when the median relative difference is under 5%. It is unproven below 90% coverage, and fails when more than 10% of the Datadog series have no partner. Other flags: `--api-url` and `--ca-file` (as in [extract](extract.md)), `--dashboard` (Datadog ids), `--window` (1h), `--step`, `--mappings`, `--no-mappings`, `--strategy`, `--sample-interval`, `--json`.

## Dynatrace

opsmk does not translate DQL yet, so there is no pair of queries to run and nothing can pass. What is built is the part that needs no translation: saying which panel queries parity will never be able to compare.

```bash
opsmk parity panels -i snapshot.json --json parity/panels.json
```

On a Dynatrace snapshot `parity panels` sends no request and needs no `--open`. Each panel query gets one of two results:

- **limited**: the query reads a metric key under `dt.` or `builtin:`. A OneAgent or the platform produces those keys. A dual-write gateway does not carry them, so the open backend has no copy to compare. This does not change when translation is built.
- **unproven**: every other query. There is no open-side query to compare yet. When what the query reads is not fully known (`assumed` in the snapshot), the reason says it may also read OneAgent keys.

```text
Panel parity for Dynatrace: 0 pass, 0 fail, 2 limited, 4 unproven of 6 panel queries. Nothing was queried.
  limited   Hosts (synthetic) / CPU [a]: reads dt.host.cpu.usage: a OneAgent or the platform produces these keys, a dual-write gateway does not carry them, so the open side has no copy to compare
```

The overall status is fail if any check fails, else unproven if any is unproven, else limited if any is limited. Only a run where every check passes is a pass. `opsmk check` reads `limited` as it reads `unproven`: not a failure, and not evidence of parity.

What is not proven for Dynatrace:

- The limited rule is on the key's name. It was not checked on a tenant with a OneAgent host: the recorded trial tenant had none. The example above is synthetic.
- Panel parity against the tenant is not built. The results of the three seeded `timeseries` queries are recorded in `testdata/dynatrace/platform/` and have a pinned reading, so the Dynatrace side can be built on them once DQL translates.
- Alert parity is unproven. The source side is recorded and read: the seeded detector's firing history was captured once from `dt.davis.events` (36,201 bytes scanned, `testdata/dynatrace/platform/query_davis_events_detector.json`), and opsmk reads it into firings matched to the detector by its settings object id: one firing, for `region="us-east"`, 2026-12-24 21:20 to 21:36 UTC. The series that made it fire is recorded beside it. The open side does not exist: no rule is translated, so the pair is unproven with the reason "no translated rule yet". The `parity alerts` command itself has no Dynatrace side. It does not query Dynatrace events, which Dynatrace bills by bytes scanned, and it does not take a recorded file.
- `parity ingest --vendor` reads Datadog or a Prometheus stand-in. It does not read Dynatrace.

Exit code 1 when a check fails. Commit the JSON results under `parity/` in the migration repo, where `opsmk check` reads them. See the [parity guide](../guides/dual-write-and-parity.md).
