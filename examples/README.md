# Examples

- [`github-actions/migration-check.yml`](github-actions/migration-check.yml): a workflow for a migration repo that runs `opsmk check` through this repository's GitHub Action ([`action.yml`](../action.yml)) on every pull request, then `promtool check rules` and the generated unproven-alert tests.

## The migration repo

`opsmk check` expects the folder `opsmk translate` writes, committed, plus parity results:

```
migration/
  .opsmk-generated.json         what translate wrote: commit it, it decides what a re-run may replace or remove
  report/fidelity.json          grades and notes for every asset
  prometheus/*.rules.yaml       alerting rules
  perses/*.json                 dashboards (default format)
  grafana/*.json                with --dashboards grafana or both
  openslo/*.yaml                OpenSLO v1 SLOs, one per metric SLO and time window
  parity/ingest.json            opsmk parity ingest --json (step 0)
  parity/alerts.json            opsmk parity alerts --json
  parity/panels.json            opsmk parity panels --json
  parity/unproven-alerts.test.yaml   opsmk parity alerts --tests parity
```

Try it on the synthetic corpus:

```sh
opsmk translate -i testdata/datadog/dashboards-snapshot.json -o /tmp/migration
opsmk check /tmp/migration
```
