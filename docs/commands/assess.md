# opsmk assess

Sizes the migration. It runs the same translation as `opsmk translate` in memory and prints assets by kind and grade, dashboard panels by grade, the share that translates automatically, the assets to retire, and an effort estimate. Nothing is written.

```bash
opsmk assess -i snapshot.json
opsmk assess -i snapshot.json --usage usage.csv --format json
```

Real output on the synthetic snapshot in `testdata/datadog/`:

```text
Estate: 240 datadog assets
  ...
Translated automatically: 90%
Metric names: 11 with no mapping
Effort estimate: 78.0 hours
```

| Flag | Default | Meaning |
|---|---|---|
| `-i, --input` | `snapshot.json` | Snapshot from `opsmk extract` |
| `--usage` | none | Usage CSV for retirement. Without it, nothing is proposed for retirement. |
| `--idle-days` | 90 | Retire assets unused for more than this many days |
| `--now` | `SOURCE_DATE_EPOCH` or today | Reference date for idleness, `YYYY-MM-DD` |
| `--format` | `text` | `text` or `json` |
| `--effort-review-monitor`, `-panel`, `-slo` | 0.25, 0.1, 0.25 | Hours to review an approximate asset |
| `--effort-rebuild-monitor`, `-panel`, `-slo` | 1, 0.5, 1 | Hours to rebuild a manual asset |
| `--effort-retire` | 0.05 | Hours to sign off a retirement |
| `--mappings`, `--no-mappings` | built-in packs | Mapping packs to use, or none |
| `--strategy` | `UnderscoreEscapingWithSuffixes` | The backend's OTLP translation strategy |
| `--sample-interval`, `--step` | `1m` | Scrape interval and PromQL step |

The effort model is hours per item times the count. The defaults are a starting point, not a measurement. Set your own with the `--effort-*` flags.

Assess runs the translation, so it stops the same way on a Dynatrace snapshot, with exit code 1 and no estimate:

```text
opsmk: assess: translate: vendor "dynatrace" is not supported yet (supported: datadog)
```
