# opsmk translate

Reads a snapshot and writes open formats, grading every asset exact, approximate or manual. Every non-exact grade carries a note.

```bash
opsmk translate -i snapshot.json -o migration
opsmk translate -i snapshot.json -o migration --dashboards both
```

Real output on the synthetic snapshot in `testdata/datadog/`:

```text
Translated 240 assets from testdata/datadog/snapshot.json (240 monitors, 0 dashboards, 0 SLOs): 0 exact, 219 approximate, 21 manual (91% automatic).
Metric names: 6 with no mapping, 0 mapped but needing a query transform (mappings: built-in, 33 entries).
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
| `loki/datadog-log-monitors.rules.yaml` | Loki alerting rules (LogQL) for log monitors, laid out the same way. Written only when the snapshot has log monitors |
| `perses/<name>.json`, `grafana/<name>.json` | One dashboard per dashboard |
| `openslo/<name>.yaml` | One OpenSLO v1 file per metric SLO and time window |
| `report/fidelity.html`, `.json`, `.md` | The report: offline HTML, JSON for tools, and a pull request summary |
| `report/unmapped-metrics.json` | Metric names that still need a mapping |
| `.opsmk-generated.json` | What translate wrote. Commit it. |

A monitor graded manual gets no rule. A trace-analytics monitor is always manual, since Tempo has no ruler; its note gives the TraceQL. A dashboard panel that reads logs is written as a Loki panel in both formats. One that reads spans is a Tempo panel in Grafana output and a text panel in Perses output. A dashboard panel that cannot be translated becomes a text panel holding the original queries and the reason, and a dashboard takes the grade of its worst panel. Monitor and time-slice SLOs are manual and get no file. Notification routes are counted and skipped.

A re-run replaces and removes only the files it recorded writing, refuses to replace any other file without `--force`, and never writes through a symlink. The output is the same for the same snapshot, except the report's generation time. Set `SOURCE_DATE_EPOCH` to fix it. See [Read the fidelity report](../guides/fidelity-report.md).

A snapshot from another source than Datadog is not translated. On a Dynatrace snapshot the command stops with exit code 1 and writes nothing:

```text
opsmk: translate: vendor "dynatrace" is not supported yet (supported: datadog)
```
