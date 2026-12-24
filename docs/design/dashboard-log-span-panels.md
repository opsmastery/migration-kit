# Design: dashboard panels that read logs or spans

Status: accepted, 2026-12-22. Follows [log-trace-monitors.md](log-trace-monitors.md), whose translators these panels reuse.

## Goal

A Datadog dashboard widget whose queries read logs or spans was graded manual (`QUERY_NOT_METRIC`), and a `log_stream` widget was unsupported. With this change the Grafana writer queries them in Loki (LogQL) and Tempo (TraceQL metrics). Perses output keeps them as text panels, because opsmk lints Perses output with `percli` and the Perses Loki and Tempo plugins are not part of that check yet.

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

`prometheus.Options.Events` is a hook for panels that read logs or spans. The Grafana writer sets it to `grafana.TranslateEvents`; without it such a panel is manual with `EVENT_PANEL_AS_TEXT`. `opsmk translate` translates each dashboard twice when it writes both formats, once per format. The report uses the Perses result (the lower grade) when Perses is written, and Grafana's otherwise.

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

## Checks

- Conformance cases in `conformance/datadog-dashboard-events/`: widget in, targets, grade and note codes out, plus the Perses path staying text.
- `TestDashboardCorpusGrafana` pins the corpus written for Grafana only.
- When the cases were written, every target query in them, and every Loki and Tempo query of the corpus written for Grafana, was accepted by the lab's Loki 3.7.11 (`/loki/api/v1/query`, `/loki/api/v1/query_range`) and Tempo 2.10.10 (`/api/metrics/query`, `/api/metrics/query_range`), with `$__auto` and `$__range` filled in. On 2026-12-24 the template variable cases were checked the same way with `${name:regex}` filled in as Grafana would for All (`.*`) and for two values (`(web|api)`): all accepted. A selector with only `service_name=~".*"` was refused (HTTP 400), which is why the `.+` matcher is added. The panel JSON was not loaded into a Grafana instance.

## Not covered

- Perses Loki and Tempo panels.
- Template variables in a quoted phrase, inside a value, or in a comparison.
- Formulas over log or span queries, and Datadog's `group_by` limit and sort (Grafana's bar gauge shows 10).
- Span lists (`list_stream` over spans) and APM widgets (`trace_service`).
