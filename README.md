# Observability Migration Kit (`opsmk`)

Move the assets locked inside an observability vendor (dashboards, monitors and SLOs) into open formats, and prove the result behaves the same.

`opsmk` is vendor-neutral. It converts to Prometheus alerting rules, Perses or Grafana dashboards and OpenSLO, not to any one paid platform.

> **Status: pre-alpha.** Datadog monitors, dashboards and metric SLOs are extracted and translated into graded Prometheus alerting rules, Perses or Grafana dashboards and OpenSLO, with a fidelity report. The parity commands, the dual-write Collector config and the offline CI check are built and tested on a lab, not yet on a production estate. See [docs/PLAN.md](docs/PLAN.md) for what is built and what is next.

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
| `opsmk prune` | Mark unused assets for retirement | M3, built (CSV usage, from `tvt usage` or an export) |
| `opsmk parity ingest\|alerts\|panels` | Prove equivalence; `alerts --tests` writes promtool tests for unproven alerts | M3, built |
| `opsmk parity slo` | Compare error-budget consumption | M5 |
| `opsmk collector-config` | Generate a dual-write Collector config | M4, built |
| `opsmk check` | Offline CI check of a migration repo (also a GitHub Action, `action.yml`) | M4, built |
| `opsmk mcp` | Read-only MCP server | M5 |

## Quickstart

Download a release archive for Linux or macOS and put `opsmk` on your `PATH` (or `make build` for `bin/opsmk`). Then, without a vendor account, translate the synthetic estate in this repository:

```bash
opsmk assess -i testdata/datadog/snapshot.json
opsmk translate -i testdata/datadog/snapshot.json -o /tmp/opsmk-out
open /tmp/opsmk-out/report/fidelity.html
```

On your own Datadog estate, with a read-only key (scopes in the [extract guide](docs/guides/extract-datadog.md)):

```bash
export DATADOG_API_KEY=... DATADOG_APP_KEY=...   # DD_SITE for EU and other sites
opsmk extract -o snapshot.json
opsmk translate -i snapshot.json -o migration
```

`translate` writes Prometheus rules, Perses dashboards, OpenSLO files and a fidelity report (offline HTML, JSON, and Markdown for a pull request). Every asset is graded, and anything that cannot be translated safely is listed for a person instead of guessed.

The [guides](docs/guides/README.md) walk through the rest: reading the report, the dual-write window, parity, and the migration pull request.

## Build

```bash
go mod tidy          # first time, to fetch dependencies
make ci              # vet, test, guards
make build           # bin/opsmk
```

Requires Go 1.26 or later.

## Documents

- [docs/guides/](docs/guides/README.md): user guides
- [docs/SPEC.md](docs/SPEC.md): what we are building and why (generated from the Spec; do not edit by hand)
- [docs/PLAN.md](docs/PLAN.md): milestones and exit gates
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md): the IR, packages and dual-write design
- [docs/AI-DEVELOPMENT.md](docs/AI-DEVELOPMENT.md): how AI assistance is used on this project, and its limits
- [docs/adr/](docs/adr/): decisions and their reasons
- [CONTRIBUTING.md](CONTRIBUTING.md), [SECURITY.md](SECURITY.md)

## License

Apache License 2.0. Vendor and product names are trademarks of their owners and are used only to identify what the tool reads from or writes to; see [NOTICE](NOTICE).
