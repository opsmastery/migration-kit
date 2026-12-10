# Observability Migration Kit (`opsmk`)

Move the assets locked inside an observability vendor (dashboards, monitors and SLOs) into open formats, and prove the result behaves the same.

`opsmk` is vendor-neutral. It converts to Prometheus alerting rules, Perses or Grafana dashboards and OpenSLO, not to any one paid platform.

> **Status: pre-alpha.** Datadog monitors and dashboards can be extracted and translated into graded Prometheus alerting rules, Perses and Grafana dashboards, with a fidelity report (M1, M2). The parity commands (M3), the dual-write Collector config and the offline CI check (M4) are built and tested on the lab, not yet on a real estate. See [docs/PLAN.md](docs/PLAN.md) for what is built and what is next.

## How it works

1. **Extract** dashboards, monitors and SLOs through the source's documented APIs. Read-only.
2. **Prune** what nobody uses, from a usage export, so it is retired instead of migrated.
3. **Translate** queries into open formats. Every asset gets a fidelity grade, exact, approximate or manual, and a plain-English note on anything that changed meaning.
4. **Verify** in two stages: first that both backends hold the same data, then that old and new alerts, panels and SLOs behave the same over the same window.
5. **Review** approved assets as a pull request. Humans choose the cutover date.

## Sources and targets

| | Sources | Targets |
|---|---|---|
| First | Datadog, Grafana | Prometheus rules, Perses, Grafana JSON, OpenSLO |
| Next | New Relic, Splunk, Prometheus-compatible stores, Zabbix, Nagios, Kibana | Alertmanager routes |
| Later | Dynatrace, legacy check-based tools, managed cloud monitoring | Managed Prometheus and Grafana |

The full list, with phases, is in [docs/SPEC.md](docs/SPEC.md).

## Commands

| Command | Does | Planned |
|---|---|---|
| `opsmk extract` | Snapshot a source estate | M1, built |
| `opsmk translate` | Translate and grade: Prometheus rules, Perses dashboards (Grafana with `--dashboards grafana` or `both`), OpenSLO SLOs | M1, M2 and RC, built |
| `opsmk assess` | Estate size, translatable share, retire candidates, effort estimate | M2, built |
| `opsmk prune` | Mark unused assets for retirement | M3, built (CSV usage) |
| `opsmk parity ingest\|alerts\|panels` | Prove equivalence; `alerts --tests` writes promtool tests for unproven alerts | M3, built |
| `opsmk parity slo` | Compare error-budget consumption | M5 |
| `opsmk collector-config` | Generate a dual-write Collector config | M4, built |
| `opsmk check` | Offline CI check of a migration repo (also a GitHub Action, `action.yml`) | M4, built |
| `opsmk mcp` | Read-only MCP server | M5 |

## Try it

```bash
# An API key, and an application key scoped to monitors_read, dashboards_read,
# slos_read and (for opsmk parity alerts) events_read. DD_SITE for EU and other sites.
export DATADOG_API_KEY=... DATADOG_APP_KEY=...
opsmk extract -o snapshot.json
opsmk translate -i snapshot.json -o opsmk-out
open opsmk-out/report/fidelity.html
```

Without a Datadog account, translate the synthetic corpus instead:

```bash
make build
bin/opsmk translate -i testdata/datadog/snapshot.json -o /tmp/opsmk-out
```

`translate` writes a Prometheus rule file, a fidelity report (JSON, offline HTML and Markdown for a pull request) and a list of metric names that still need a mapping. Monitors that cannot be translated safely get no rule and are listed for a person to handle.

## Build

```bash
go mod tidy          # first time, to fetch dependencies
make ci              # vet, test, guards
make build           # bin/opsmk
```

Requires Go 1.24 or later.

## Documents

- [docs/SPEC.md](docs/SPEC.md): what we are building and why (generated from the Spec; do not edit by hand)
- [docs/PLAN.md](docs/PLAN.md): milestones and exit gates
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md): the IR, packages and dual-write design
- [docs/AI-DEVELOPMENT.md](docs/AI-DEVELOPMENT.md): how AI assistance is used on this project, and its limits
- [docs/adr/](docs/adr/): decisions and their reasons
- [CONTRIBUTING.md](CONTRIBUTING.md), [SECURITY.md](SECURITY.md)

## License

Apache License 2.0. Vendor and product names are trademarks of their owners and are used only to identify what the tool reads from or writes to; see [NOTICE](NOTICE).
