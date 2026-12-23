# opsmk translate

Reads a snapshot and writes open formats, grading every asset exact, approximate or manual. Every non-exact grade carries a note.

```bash
opsmk translate -i snapshot.json -o migration
opsmk translate -i snapshot.json -o migration --dashboards both
```

Real output on the synthetic snapshot in `testdata/datadog/`:

```text
Translated 240 assets from testdata/datadog/snapshot.json (240 monitors, 0 dashboards, 0 SLOs): 0 exact, 216 approximate, 24 manual (90% automatic).
Metric names: 11 with no mapping, 0 mapped but needing a query transform (mappings: built-in, 28 entries).
Wrote out. Open out/report/fidelity.html to review.
```

| Flag | Default | Meaning |
|---|---|---|
| `-i, --input` | `snapshot.json` | Snapshot from `opsmk extract` or `opsmk prune` |
| `-o, --out` | `opsmk-out` | Output folder |
| `--dashboards` | `perses` | `perses`, `grafana` or `both` |
| `--mappings`, `--no-mappings` | built-in packs | Your packs, or none (metric names are only sanitised) |
| `--strategy` | `UnderscoreEscapingWithSuffixes` | The backend's OTLP translation strategy, one of four values in `--help` |
| `--force` | off | Replace files in the output folder that opsmk did not record writing |

## Output

| File | What |
|---|---|
| `prometheus/datadog-monitors.rules.yaml` | Alerting rules, with untranslated monitors listed at the top |
| `perses/<name>.json`, `grafana/<name>.json` | One dashboard per dashboard |
| `openslo/<name>.yaml` | One OpenSLO v1 file per metric SLO and time window |
| `report/fidelity.html`, `.json`, `.md` | The report: offline HTML, JSON for tools, and a pull request summary |
| `report/unmapped-metrics.json` | Metric names that still need a mapping |
| `.opsmk-generated.json` | What translate wrote. Commit it. |

A monitor graded manual gets no rule. A dashboard panel that cannot be translated becomes a text panel holding the original queries and the reason, and a dashboard takes the grade of its worst panel. Monitor and time-slice SLOs are manual and get no file. Notification routes are counted and skipped.

A re-run replaces and removes only the files it recorded writing, refuses to replace any other file without `--force`, and never writes through a symlink. The output is the same for the same snapshot, except the report's generation time. Set `SOURCE_DATE_EPOCH` to fix it. See [Read the fidelity report](../guides/fidelity-report.md).

A snapshot from another source than Datadog is not translated. On a Dynatrace snapshot the command stops with exit code 1 and writes nothing:

```text
opsmk: translate: vendor "dynatrace" is not supported yet (supported: datadog)
```
