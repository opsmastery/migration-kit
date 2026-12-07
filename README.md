# Observability Migration Kit (`opsmk`)

Move the assets locked inside an observability vendor (dashboards, monitors and SLOs) into open formats, and prove the result behaves the same.

`opsmk` is vendor-neutral. It converts to Prometheus alerting rules, Perses or Grafana dashboards and OpenSLO, not to any one paid platform.

> **Status: pre-alpha.** The design is written down; the code is a scaffold. Nothing here migrates anything yet. See [docs/PLAN.md](docs/PLAN.md) for what is built and what is next.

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
| `opsmk extract` | Snapshot a source estate | M1 |
| `opsmk translate` | Translate and grade | M1 |
| `opsmk assess` | Estate size, translatable share, retire candidates | M2 |
| `opsmk prune` | Mark unused assets for retirement | M3 |
| `opsmk parity ingest\|alerts\|panels\|slo` | Prove equivalence | M3, M5 |
| `opsmk collector-config` | Generate a dual-write Collector config | M4 |
| `opsmk check` | Offline CI check of a migration repo | M4 |
| `opsmk mcp` | Read-only MCP server | M5 |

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
