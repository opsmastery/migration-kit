# opsmk check

Offline CI check of a migration repo: the folder `opsmk translate` writes, committed, plus the parity results under `parity/`. It reads files only and needs no network or credentials.

```bash
opsmk check migration
opsmk check migration --min-auto 0.9 --max-manual 30 --require-parity --format json
```

Real output on the folder translated from the synthetic snapshot:

```text
opsmk check out: OK (240 assets, 292 rules, 0 dashboard files, 0 SLO files, 0 parity results; 0 errors, 0 warnings)
```

It checks that:

- `report/fidelity.json` parses, every non-exact asset has a note, and the coverage totals match the rows;
- every rule file parses, every alert's `opsmk_grade` label matches the report, and every translated monitor has a rule. Prometheus rule files are parsed with the PromQL parser; the Loki rule file (`loki/`) is checked for its structure only, since opsmk has no LogQL parser;
- every dashboard file the report lists exists and is a Perses or Grafana dashboard;
- parity results under `parity/` have no failures, and an ingest pass exists before alert or panel results count.

| Flag | Default | Meaning |
|---|---|---|
| `--min-auto` | none | Minimum share of assets translated automatically, 0 to 1 |
| `--max-manual` | -1 (no limit) | Maximum number of assets that need manual work |
| `--require-parity` | off | Every translated alert needs a parity result, and an unproven one needs a promtool test |
| `--format` | `text` | `text` or `json` |

Exit code 0 when there are no errors, 1 on any error finding. A GitHub Action wraps it in `action.yml`. See [Review a migration pull request](../guides/migration-pr.md).
