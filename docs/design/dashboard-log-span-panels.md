# Design: dashboard panels that read logs or spans

Status: accepted, 2026-12-22. Follows [log-trace-monitors.md](log-trace-monitors.md), whose translators these panels reuse.

## Goal

A Datadog dashboard widget whose queries read logs or spans was graded manual (`QUERY_NOT_METRIC`), and a `log_stream` widget was unsupported. With this change the Grafana writer queries them in Loki (LogQL) and Tempo (TraceQL metrics). Perses output queries the log panels in Loki and keeps the span panels as text (added 2026-12-24, see Perses below).

## Reader

A widget query with `data_source` `logs` or `spans` is written in the monitor syntax of [log-trace-monitors.md](log-trace-monitors.md), without a window or threshold:

```text
logs("status:error").index("*").rollup("count").by("service")
trace-analytics("service:frontend @duration:>1s").rollup("count")
```

`lang.ParseDatadogEventQuery` reads it. A query that parses is approximate with `EVENT_QUERY`. These stay manual in the reader:

- a widget that mixes metric, log and span queries, or a formula that combines them (`EVENT_QUERY_MIXED`); a formula that only shows one query is fine;
- a search whose template variable cannot become a matcher (`EVENT_TEMPLATE_VARIABLE`), see below;
- a query that does not parse (`QUERY_PARSE_ERROR`).

Template variables (added 2026-12-24): a bare `$env` in a log or span search becomes `env:$env`, using the variable's `prefix`, and `env:$env.value` becomes `env:$env`, as Datadog expands them. These stay manual with `EVENT_TEMPLATE_VARIABLE`, with the reason in the note:

- a variable the dashboard does not define;
- a bare `$team` or `$team.value` whose variable has no prefix;
- a `$` anywhere other than a whole value of a key: in a quoted phrase, part of a value (`pre$env`), or in a comparison (`@duration:>$d`).

A `log_stream` widget becomes a `logs` panel (a new IR panel type) with one log query. Its columns are dropped with `DISPLAY_OPTIONS_DROPPED`.

## Translation

`prometheus.Options.Events` is a hook for panels that read logs or spans. `events.Translate` (`internal/target/events`) does the work for both writers, with the windows each one fills in: the Grafana writer sets the hook to `grafana.TranslateEvents`, Perses to `perses.TranslateEvents`. Without a hook such a panel is manual with `EVENT_PANEL_AS_TEXT`. `opsmk translate` translates each dashboard twice when it writes both formats, once per format. The report uses the Perses result (the lower grade) when Perses is written, and Grafana's otherwise.

| Panel | Logs | Spans |
|---|---|---|
| timeseries | LogQL metric query over `[$__auto]` (`EVENT_PANEL_INTERVAL`) | TraceQL metrics range query |
| stat, table, toplist | instant LogQL query over `[$__range]` (`EVENT_PANEL_WHOLE_RANGE`) | TraceQL metrics instant query |
| logs | LogQL log query | none |
| heatmap, distribution | manual (`EVENT_PANEL_TYPE_UNSUPPORTED`) | manual |

The LogQL comes from `loki.TranslateMonitor` and `loki.TranslateSearch`, the TraceQL from `tempo.TranslateSearch` and `tempo.MetricsQuery`, with their notes. A span duration panel gets the unit seconds (`SPAN_DURATION_SECONDS`). A rollup with no TraceQL metrics function here, such as an average duration, is manual (`SPAN_ROLLUP_UNSUPPORTED`).

A template variable value is written as Grafana's `${env:regex}` in a regex match, with `TEMPLATE_VARIABLE`: `deployment_environment=~"${env:regex}"` in LogQL, `resource.deployment.environment =~ "${env:regex}"` in TraceQL. Grafana fills it in with the selected values as an escaped alternation, or `.*` for All (the variable's all value). Loki refuses a stream selector whose only matchers can match an empty value, which `.*` does, so a variable never counts as the positive stream matcher: when no other matcher selects streams, `service_name=~".+"` is added (`LOG_STREAM_SELECTOR_ADDED`). TraceQL compares a span status, a duration and an HTTP status code as non-strings, so a variable on `status`, `@duration` or `@http.status_code` is manual (`SPAN_SEARCH_UNSUPPORTED`). The variables list their values from Prometheus (`label_values`), as for metric panels, so a value that exists only in logs or spans is not offered.

Monitors do not take template variables: `loki.TranslateSearch`, `loki.TranslateMonitor` and `tempo.TranslateSearch` keep a `$` value literal. The Grafana writer calls the `...With` forms with `Variables: true`.

Grafana targets use the data source variables `loki_datasource` and `tempo_datasource`, added after `datasource` only when a panel uses them. Loki targets set `expr` and `queryType` (`range` or `instant`). Tempo targets set `queryType: traceql`, `query` and `metricsQueryType` (`range` or `instant`).

## Perses

Perses v0.55.1 pins the plugins Loki 0.7.1 (`LokiTimeSeriesQuery`, `LokiLogQuery`), LogsTable 0.4.1 and Tempo 0.60.1. The Tempo plugin has only `TempoTraceQuery`, a trace search, and no TraceQL metrics query, so a span panel is manual in Perses with `SPAN_PANEL_UNSUPPORTED`, and the note says to write the dashboard for Grafana.

| Panel | Perses |
|---|---|
| timeseries | `TimeSeriesChart` with `LokiTimeSeriesQuery`, window `[1m]` (`EVENT_PANEL_INTERVAL`) |
| stat | `StatChart` with `LokiTimeSeriesQuery`, window `[${__range_ms}ms]`, calculation `last` (`EVENT_PANEL_WHOLE_RANGE`) |
| toplist, table | `BarChart` (calculation `last`) or `Table`, same window |
| logs | `LogsTable` with `LokiLogQuery` |

The windows are what Perses fills in for every plugin. A dashboard gives each plugin `__range`, `__range_s` and `__range_ms`; `$__interval` and `$__rate_interval` are Prometheus plugin variables, and Loki would refuse them as written. `__range` is human readable ("6 hours") and `__range_s` can have decimals, which LogQL durations refuse, so the range window is `${__range_ms}ms`. With no per-step interval, a time series counts a fixed minute at each point. A stat panel's query covers the whole range at every point, so its calculation is `last`, not `mean`. Template variables are written as `${name:regex}`, which Perses fills in the same way as Grafana.

`scripts/lint-dashboards.sh` pins the Loki and LogsTable archives with their checksums, so `make dashboards-lint` checks these panels. Tempo is not pinned, since no Perses panel uses it.

## Checks

- Conformance cases in `conformance/datadog-dashboard-events/`: widget in, targets, grade and note codes out. Each case also checks the Perses path: a log panel has the Grafana LogQL with Perses's windows and a Loki query plugin, and a span panel is manual with `SPAN_PANEL_UNSUPPORTED`.
- `TestDashboardCorpusGrafana` pins the corpus written for Grafana only.
- When the cases were written, every target query in them, and every Loki and Tempo query of the corpus written for Grafana, was accepted by the lab's Loki 3.7.11 (`/loki/api/v1/query`, `/loki/api/v1/query_range`) and Tempo 2.10.10 (`/api/metrics/query`, `/api/metrics/query_range`), with `$__auto` and `$__range` filled in. On 2026-12-24 the template variable cases were checked the same way with `${name:regex}` filled in as Grafana would for All (`.*`) and for two values (`(web|api)`): all accepted. A selector with only `service_name=~".*"` was refused (HTTP 400), which is why the `.+` matcher is added. The panel JSON was not loaded into a Grafana instance. On 2026-12-24 the Perses output of every case and of the corpus passed `percli lint` with the Loki and LogsTable plugins, a Loki query with a field the schema does not allow failed it, and the lab's Loki accepted every Perses LogQL query with `${__range_ms}` filled in as 3600000. The Perses dashboards were not loaded into a Perses server.

## Not covered

- Span panels in Perses (no TraceQL metrics query plugin in Perses v0.55.1).
- Template variables in a quoted phrase, inside a value, or in a comparison.
- Formulas over log or span queries, and Datadog's `group_by` limit and sort (Grafana's bar gauge shows 10).
- Span lists (`list_stream` over spans) and APM widgets (`trace_service`).
