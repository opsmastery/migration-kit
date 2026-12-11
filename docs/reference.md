# Configuration reference

opsmk has no configuration file. Behavior comes from flags, a few environment variables and the files below.

## Environment variables

| Variable | Used by | Meaning |
|---|---|---|
| `DATADOG_API_KEY` | `extract`, `parity alerts`, `parity panels` | Datadog API key |
| `DATADOG_APP_KEY` | same | Application key. Scopes: `monitors_read`, `dashboards_read`, `slos_read`; add `events_read` for `parity alerts` and `timeseries_query` for `parity panels`. |
| `DD_SITE` or `DATADOG_SITE` | same | Site other than `datadoghq.com`, such as `datadoghq.eu`. Must be a Datadog domain. |
| `SOURCE_DATE_EPOCH` | `translate`, `assess`, `prune` | Fixes the report's generation time and the reference date, for reproducible output |

Credentials are never accepted as flags. Endpoints and keys in the generated Collector config are `${env:...}` references. Names are in `collector.env.example`.

## Files

| File | Written by | Format |
|---|---|---|
| `snapshot.json` | `extract` | `opsmk.dev/ir/v1alpha1`. One entry per monitor, dashboard or SLO, with its queries and origin. Mode 0600. |
| `snapshot.pruned.json` | `prune` | The same, with retired assets marked |
| Usage CSV | You, or `tvt usage` | `asset_id,last_used` or `kind,id,last_used[,source]`. An asset with no row is never retired. |
| Mapping packs | You, or the built-in set | YAML, `opsmk.dev/mapping/v1alpha1`. See [mappings/README.md](../mappings/README.md). |
| `report/fidelity.json` | `translate` | The graded report that `check` reads |
| `.opsmk-generated.json` | `translate` | The list of files translate wrote. Commit it. |
| `parity/*.json` | `parity ... --json` | Results that `check` reads |

## Grades

| Grade | Meaning |
|---|---|
| exact | Same behavior, proven against fixtures |
| approximate | Translated; the note says what may differ |
| manual | Not translated safely; rebuild by hand |
| retire | Unused, from usage evidence (`prune`) |

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Success. For `check`, no error findings. |
| 1 | Any error: bad flags, a failed request, a file that could not be written, a failed `check`, a failed parity check. The message goes to standard error. |

## Defaults worth knowing

Idle period 90 days. Alert parity window 336 hours, panel parity window 1 hour, ingest window 10 minutes. Alert pass: every old firing matched within 5 minutes, extra firings at most 10%. Panel pass: median relative difference under 5%, coverage at least 90%.
