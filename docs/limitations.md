# Known limitations

Read these before you rely on a result. opsmk is a release candidate, and its grades are a review aid, not a guarantee.

## What was tested

- It was tested against a lab Datadog account and a synthetic estate. It has not been run on a production estate.
- On the synthetic snapshot of 240 monitors, 0 assets are graded exact, 219 approximate and 21 manual. A translated query is never graded exact ([ADR 0009](adr/0009-when-exact.md)): Datadog rolls points up before it aggregates and the target resamples at its own interval, so no query shape behaves identically in general. Parity on your own data is the proof.
- The effort estimate uses default hours per item. It is a starting point, not a measurement.

## What it reads and writes

- Datadog is the only source that translates. Dynatrace can be extracted, assessed and pruned, and nothing is translated: every Dynatrace asset is graded manual, `translate` refuses a Dynatrace snapshot, and `assess` counts the snapshot's own grades, so its estimate is the cost of rebuilding everything by hand. Other sources are planned, not built.
- For Dynatrace, `opsmk prune` has evidence for Dashboards only, from views in the query log that `tvt usage --source dynatrace` reads over 30 days. Detectors, SLOs, Notebooks and Dashboards with no logged view are never proposed for retirement.
- Dynatrace is read through the platform APIs with a platform token, as recorded from one SaaS trial tenant. Classic dashboards, metric events, classic SLOs and Managed clusters are not read. Tiles other than `data` tiles with a line chart, notebook sections other than `dql`, and dashboard variables are kept with a note and not understood. See the [Dynatrace guide](guides/extract-dynatrace.md).
- Dynatrace usage evidence is thin by design. The Dynatrace query log masks string literals, so it shows that a Dashboard's queries ran and which metric keys and tables they read, never which filter values were used (Telemetry Value Tracker's [ADR 0015](https://github.com/opsmastery/tvt/blob/main/docs/adr/0015-dynatrace-on-a-platform-only-tenant.md)).
- What each Dynatrace query reads (`reads` in the snapshot) is a list of names, not the query's meaning. A query the extractor does not fully understand is marked `assumed`, and the names are then a lower bound.
- No Dynatrace asset can pass parity yet. `parity panels` on a Dynatrace snapshot queries nothing: it reports a panel query that reads a `dt.*` or `builtin:*` key as limited (a OneAgent or the platform produces it, and a dual-write gateway does not carry it) and every other one as unproven. Neither is a pass.
- The limited rule is on the metric key's name. It was never checked on a tenant with a OneAgent host: the recorded tenant had none. A key a OneAgent produces under another prefix is not caught, and a query whose reading is assumed may read such keys without being marked.
- Dynatrace alert parity is unproven. opsmk can read a detector's firing history from a recorded result of a query on `dt.davis.events`, and one such result is recorded and tested: one detector, one firing, one tenant. Nothing is translated, so there is no rule on the open side to compare it with, and `opsmk parity alerts` has no Dynatrace side: it neither sends that query (Dynatrace bills it by bytes scanned) nor reads a recorded one. `parity ingest` does not read Dynatrace.
- `opsmk assess` counts what the reader extracted. Ready-made documents are counted apart, from a count the reader writes into the snapshot. Classic dashboards, metric events, classic SLOs and Managed clusters are never read, so assess names them and cannot count them.
- The Dynatrace reader was never run on a tenant with classic apps or on Managed.
- Anomaly, outlier and forecast monitors are graded manual and get no rule.
- Log monitors become Loki rules in LogQL. Attributes are read as structured metadata, the way Loki stores OTLP logs; logs sent to Loki another way need a parser stage first. OR between different search keys, NOT over a group, free-text matching by word, and log indexes have no LogQL equivalent. A below-threshold log alert does not fire when the logs stop entirely. See [the design](design/log-trace-monitors.md).
- Trace-analytics monitors are graded manual and get no rule, because Tempo has no alerting ruler. The note gives the TraceQL to build the alert on in Grafana.
- LogQL and TraceQL output is checked against conformance cases, not by a parser in the build: no Loki or Tempo code is linked into opsmk.
- Dashboard widgets that read logs are translated to LogQL for Grafana and Perses. Widgets that read spans are translated to TraceQL metrics for Grafana only; in Perses output they stay text panels, since the Perses Tempo plugin has no TraceQL metrics query. In Perses, a log time series counts a fixed minute per point: when Perses puts the points more than a minute apart, logs between them are not counted, and when closer, a log is counted more than once. A Perses log list shows Loki's default number of lines (100 unless the server sets another), and every Perses Loki query uses the project's default Loki data source. Formulas over log or span queries, heatmaps over logs, and average span durations stay manual. See [the design](design/dashboard-log-span-panels.md).
- Template variables in a log or span search are carried only as a whole value of a key (`$env`, `env:$env.value`, `env:$env`), as a regex match on Grafana's `${env:regex}` in a backtick string. These stay manual: a variable in a quoted phrase or value, inside a value, in a key, in a range or comparison, in the group-by or the measure; a bare `$env` among the values of a group; a bare `$env.value`; a variable the dashboard does not define or whose prefix is not a plain key; and, for spans, a variable on a status, a duration or an HTTP status code.
- What a carried variable does differently from Datadog: a selected value that holds a backtick breaks the query; with All selected a LogQL match also keeps logs without the label; a negated variable (`-$env`) matches nothing with All selected, where Datadog matches logs without the tag; a variable on a span attribute that is a number matches nothing. `env:$env` with no `.value` is read as the value, which Datadog's documentation does not cover and which was not checked on a Datadog account. The queries were checked against the Grafana, Loki and Tempo sources and not in running ones.
- In Perses output a carried variable is written as `${env}`, not `${env:regex}`: Perses applies a format to the all value too, so Grafana's form would match nothing with All selected. Perses does not escape selected values. A value with a dot also matches near misses, and a value with `+ * ? ( ) [ ] { } |` or a backslash matches something else or breaks the query. Checked against the Perses v0.55.1 and Loki plugin 0.7.1 sources, not in a running Perses.
- Composite monitors and monitors whose query does not parse are graded manual.
- Monitor SLOs and time-slice SLOs are manual and get no file. Only metric SLOs translate.
- Notification routes (who gets paged) are counted and skipped. Alertmanager routes are not generated.
- A metric with no mapping keeps its Datadog name and is listed in `report/unmapped-metrics.json`. Built-in mapping packs cover host metrics, APM hits and errors of HTTP server spans, Redis memory, PostgreSQL connections and JVM heap only.
- APM: Datadog's operation name (`http.request`) has no published mapping to OTel spans, so the APM pack selects server spans. A service with other server spans (gRPC) is counted together; add a `span.name` filter. No latency (`trace.<span>` distribution) entry ships yet; the writer handles distributions to histograms, but the distribution's unit is not stated in a source.
- A dashboard panel that cannot be translated becomes a text panel with the original query, and the dashboard takes the grade of its worst panel.
- `opsmk prune` keeps a monitor that a kept SLO, composite monitor or dashboard alert widget uses, but it does not follow monitor summary widgets (they select monitors by search) or references from outside the snapshot, such as Terraform or runbooks. Snapshots extracted before 0.1.0-rc.2 do not record references; extract again.

## Parity

- `opsmk parity slo` is not built, so SLO behavior is not compared.
- Parity needs data on both backends over the same window. Without it the result is unproven, which is not a pass.
- Alert parity compares firings, not notifications.
- Ingest parity needs the dual-write gateway and a Prometheus-compatible query API on each side.

## Not built yet

`opsmk mcp` and `opsmk serve` print "not implemented yet" and exit 1.

## Platforms

Release archives are for Linux and macOS, amd64 and arm64. There is no Windows build.

## Reporting a gap

If a result is wrong or a limitation is missing here, open an issue with the opsmk version, the command, and synthetic data only. Never attach a real snapshot.
