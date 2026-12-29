# Observability Migration Kit (`opsmk`)

Move the assets locked inside an observability vendor (dashboards, monitors and SLOs) into open formats, and prove the result behaves the same.

`opsmk` is vendor-neutral. It converts to Prometheus alerting rules, Perses or Grafana dashboards and OpenSLO, not to any one paid platform.

> **Status: release candidate (`v0.1.0-rc.4`).** Datadog monitors, dashboards and metric SLOs are extracted and translated into graded Prometheus alerting rules, Loki rules for log monitors, Perses or Grafana dashboards and OpenSLO, with a fidelity report. The parity commands, the dual-write Collector config and the offline CI check are built. All of it has been tested on a lab Datadog account, not yet on a production estate. Datadog is the only source that translates today. Dynatrace can be extracted, assessed and pruned; nothing is translated yet. See [known limitations](docs/limitations.md) before you rely on a result.

## How it works

1. **Extract** dashboards, monitors and SLOs through the source's documented APIs. Read-only.
2. **Prune** what nobody uses, from a usage export, so it is retired instead of migrated.
3. **Translate** queries into open formats. Every asset gets a fidelity grade, exact, approximate or manual, and a plain-English note on anything that changed meaning.
4. **Verify** in two stages: first that both backends hold the same data, then that old and new alerts, panels and SLOs behave the same over the same window.
5. **Review** approved assets as a pull request. Humans choose the cutover date.

## Sources and targets

| | Sources | Targets |
|---|---|---|
| Today | Datadog. Dynatrace: extract, assess and prune (platform APIs, nothing translated yet) | Prometheus rules, Loki rules (log monitors, LogQL), Perses, Grafana JSON, OpenSLO, OpenTelemetry Collector config; TraceQL for trace-analytics monitors, in the report notes; Loki panels for log widgets (Grafana and Perses), Tempo panels for span widgets (Grafana) |
| Next | Dynatrace translation, Grafana, New Relic, Splunk, Prometheus-compatible stores | Alertmanager routes |

Milestones are in [docs/PLAN.md](docs/PLAN.md).

## Commands

One page per command is in [docs/commands/](docs/commands/README.md).

| Command | Does | Status |
|---|---|---|
| [`opsmk extract`](docs/commands/extract.md) | Snapshot a source estate | Built |
| [`opsmk assess`](docs/commands/assess.md) | Estate size, translatable share, retire candidates, effort estimate | Built |
| [`opsmk prune`](docs/commands/prune.md) | Mark unused assets for retirement, from a usage CSV (from `tvt usage` or an export) | Built |
| [`opsmk translate`](docs/commands/translate.md) | Translate and grade: Prometheus rules, Perses dashboards (Grafana with `--dashboards grafana` or `both`), OpenSLO SLOs | Built |
| [`opsmk collector-config`](docs/commands/collector-config.md) | Generate a dual-write Collector config | Built |
| [`opsmk parity ingest\|alerts\|panels`](docs/commands/parity.md) | Check old and new behave the same; `alerts --tests` writes promtool tests for unproven alerts | Built |
| [`opsmk check`](docs/commands/check.md) | Offline CI check of a migration repo (also a GitHub Action, `action.yml`) | Built |
| `opsmk parity slo` | Compare error-budget consumption | Not built yet |
| `opsmk mcp` | Read-only MCP server | Not built yet |

## Quickstart

Download a release archive for Linux or macOS, check it and put `opsmk` on your `PATH` ([install steps](docs/guides/getting-started.md#install)), or `make build` for `bin/opsmk`. To try opsmk without a vendor account, download the synthetic snapshot from the release's tag. It is one file, and the archive does not hold it:

```bash
curl -fsSL -o sample-snapshot.json https://raw.githubusercontent.com/opsmastery/migration-kit/v0.1.0-rc.4/testdata/datadog/snapshot.json
opsmk assess -i sample-snapshot.json
opsmk translate -i sample-snapshot.json -o opsmk-out
opsmk check opsmk-out
open opsmk-out/report/fidelity.html    # xdg-open on Linux
```

None of the four commands needs a network or a clone of this repository. In a clone, the same file is `testdata/datadog/snapshot.json`.

On your own Datadog estate, with a read-only key (scopes in the [extract guide](docs/guides/extract-datadog.md)):

```bash
export DATADOG_API_KEY=... DATADOG_APP_KEY=...   # DD_SITE for EU and other sites
opsmk extract -o snapshot.json
opsmk translate -i snapshot.json -o migration
```

`translate` writes Prometheus rules, Perses dashboards, OpenSLO files and a fidelity report (offline HTML, JSON, and Markdown for a pull request). Every asset is graded, and anything that cannot be translated safely is listed for a person instead of guessed.

The [guides](docs/guides/README.md) walk through the rest: reading the report, the dual-write window, parity, and the migration pull request. The [configuration reference](docs/reference.md) lists every environment variable, file format and exit code.

## Build

```bash
go mod tidy          # first time, to fetch dependencies
make ci              # vet, test, guards
make build           # bin/opsmk
```

Requires Go 1.27.5 or later (`go.mod`; an older Go 1.21+ downloads it).

## Documents

- [docs/guides/](docs/guides/README.md): user guides
- [docs/commands/](docs/commands/README.md): one page per command
- [docs/reference.md](docs/reference.md): environment variables, file formats and exit codes
- [docs/limitations.md](docs/limitations.md): known limitations
- [docs/PLAN.md](docs/PLAN.md): milestones and exit gates
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md): the IR, packages and dual-write design
- [docs/adr/](docs/adr/): decisions and their reasons
- [CONTRIBUTING.md](CONTRIBUTING.md), [SECURITY.md](SECURITY.md)

## License

Apache License 2.0. Vendor and product names are trademarks of their owners and are used only to identify what the tool reads from or writes to; see [NOTICE](NOTICE).
