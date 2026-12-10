# Read the fidelity report

`opsmk translate` grades every asset and explains every change in meaning. Nothing is translated silently.

## Output

| File | What |
|---|---|
| `prometheus/datadog-monitors.rules.yaml` | Prometheus alerting rules, one per translated monitor |
| `perses/<name>.json` | One Perses dashboard per dashboard |
| `grafana/<name>.json` | The same dashboards for Grafana, with `--dashboards grafana` or `both` |
| `openslo/<name>.yaml` | One OpenSLO v1 SLO per metric SLO and time window |
| `report/fidelity.html` | The report to read: offline, one file |
| `report/fidelity.json` | The same, for tools and `opsmk check` |
| `report/fidelity.md` | A summary for the pull request description |
| `report/unmapped-metrics.json` | Metric names that still need a mapping |
| `.opsmk-generated.json` | What translate wrote; commit it |

## Grades

| Grade | Meaning | What to do |
|---|---|---|
| exact | Same behaviour, proven against fixtures | Nothing |
| approximate | Translated; the note says what may differ | Read the note, then prove it with parity |
| manual | Not translated safely | Rebuild it by hand; the report says why |
| retire | Unused, from usage evidence (`opsmk prune`) | Sign off; it is not migrated |

A monitor graded manual gets no rule. A dashboard panel that cannot be translated becomes a text panel holding the original queries and the reason, and a dashboard is graded by its worst panel. Monitor and time-slice SLOs are manual.

## Metric names

Datadog metric names become the names your open backend stores. The built-in mapping packs (`mappings/`) cover common integrations. A mapped metric gets the pack's name, attribute values, label renames, counter read and unit scaling. Anything the writer cannot apply is listed as `needs_transform`, and any name with no mapping is only sanitised and listed in `unmapped-metrics.json`.

Use `--mappings DIR` for your own packs, and `--strategy` to match your backend's OTLP translation strategy. See [mappings/README.md](../../mappings/README.md).

## Re-running

`translate` replaces and removes only the files it recorded writing. It refuses to replace a file it did not write unless you pass `--force`, and never writes through a symlink. The output is byte-for-byte the same for the same snapshot, apart from the report's generation time; set `SOURCE_DATE_EPOCH` to fix that too.
