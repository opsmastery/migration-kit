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

## Dynatrace

opsmk does not translate DQL yet, so on a Dynatrace snapshot assess translates nothing. It counts the grades the reader wrote into the snapshot, and those are all manual. The estimate is the cost of rebuilding everything by hand. Real output on the recorded snapshot in `testdata/dynatrace/`:

```text
Estate: 4 dynatrace assets

  kind        total  exact  approx  manual  retire  not built
  monitor         1      0       0       1       0          0
  dashboard       2      0       0       2       0          0
  slo             1      0       0       1       0          0
  (panels)        3      0       0       3       -          -
  Notebooks among the dashboards: 1.

Translated automatically: none. opsmk does not translate dynatrace queries yet, so the grades are the ones in the snapshot.
Left out: 4 ready-made documents (a Dynatrace app shipped them, they are not the tenant's own). Not in the counts above.
Not read: classic dashboards, metric events, classic SLOs, Managed clusters. They are not in the counts above; opsmk cannot say how many there are.
Parity: no asset reads a key a OneAgent produces (dt.* or builtin:*).
Retire: no usage evidence given (--usage), so nothing is proposed for retirement.

Most common notes:
  DQL_NOT_TRANSLATED               4 assets

Effort estimate: 3.5 hours
  Rebuild manual monitors                  1 x 1.00 h =    1.0 h
  Rebuild manual panels                    3 x 0.50 h =    1.5 h
  Rebuild manual SLOs                      1 x 1.00 h =    1.0 h
```

What the extra lines mean:

- **Left out.** `opsmk extract` counts the documents it saw and did not extract, and writes the counts into the snapshot (`leftOut`). A ready-made document is one a Dynatrace app shipped. A snapshot from before this was recorded prints "not recorded": extract again to get the count.
- **Not read.** The reader uses the platform APIs only. Classic dashboards, metric events, classic SLOs and Managed clusters are never read, so the estate may be larger than the count. opsmk cannot say by how much.
- **Parity limited.** An asset is listed here when one of its queries reads a metric key under `dt.` or `builtin:`. A OneAgent or the platform produces those keys. A dual-write gateway never carries them, so the open backend has no copy and [parity](parity.md) can never compare the asset. The rule is on the key's name: it was not checked against a tenant with a OneAgent host, because the recorded tenant had none.
- **Retire.** With `--usage`, only a Dashboard can be retired: `tvt usage --source dynatrace` writes rows for Dashboards alone. A detector, an SLO, a Notebook or a Dashboard with no row is never retired, however old the snapshot.

In JSON, `gradesFrom` is `snapshot` for a Dynatrace snapshot and `translation` for a Datadog one, and `leftOut`, `notRead`, `notebooks` and `parityLimited` carry the lines above.
