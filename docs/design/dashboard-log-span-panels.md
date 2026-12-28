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

Template variables (added 2026-12-24, reworked 2026-12-28). The reader resolves a variable in the search string only, word by word as `lang.ScanDatadogSearch` reads it with the search parser. It never rewrites the text composed around the search (the index, the rollup, the group-by).

| In the search | Stored as | Why |
|---|---|---|
| `$env` as a whole word, also after `-` or `NOT` | `env:$env`, with the variable's `prefix` | Datadog documents `$env` as the tag with its value (`environment:dev`) |
| `env:$env.value` | `env:$env` | Datadog documents `$env.value` as the value |
| `env:($env.value OR prod)` | `env:($env OR prod)` | the same, in a value group |
| `env:$env` | `env:$env` | read as the value. Datadog's documentation does not cover this form. The metric path has always read `{env:$env}` this way, and the two paths are kept the same. Not checked on a Datadog account |

These stay manual with `EVENT_TEMPLATE_VARIABLE`, with the reason in the note, and the query is stored as the widget wrote it:

- a variable the dashboard does not define;
- a bare `$team` whose variable has no prefix, or whose prefix is not a plain key (a space, a quote or a bracket in it);
- a bare `$env.value`, which searches the message text for the variable's value;
- a bare `$env` among the values of a group, `env:($env OR prod)`: `$env` is documented as the tag with its value, so what the group means is not known;
- a `$` anywhere other than a whole word: in a quoted phrase or a quoted value, in a key, in part of a value (`pre$env`, `$env*`), in a range or in a comparison (`@duration:>$d`);
- a `$` in the group-by or the measure: a variable that picks what to group by is not carried.

A `$` in an index is left as it is: the writer drops every index with `LOG_INDEX_IGNORED`, which names it.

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

A template variable value is written as Grafana's `${env:regex}` in a regex match, in a backtick string, with `TEMPLATE_VARIABLE`:

```text
{service_name=~".+", deployment_environment=~`${env:regex}`}
{ resource.deployment.environment =~ `${env:regex}` }
```

Why a backtick string. Grafana's regex format puts one backslash before each regex character of a selected value, writes several values as `(a|b)`, and writes the variable's all value (`.*`) as it is. The value `checkout.api` arrives as `checkout\.api`. Loki and Tempo both refuse `\.` in a double-quoted string and take a backtick string as it is. A format written in the query wins over the one the data source asks for, so the result is the same whatever the data source's own escaping is (the Loki data source doubles the backslashes, the Tempo data source escapes nothing) and whether one value, several or All is selected. Read on 2026-12-28 in the public sources: `escapeRegex` in `grafana/grafana` (`packages/grafana-data/src/text/string.ts`), the regex format, `sceneInterpolator.ts` and `MultiValueVariable.ts` in `grafana/scenes`, `pkg/logql/syntax/lex.go` in `grafana/loki` and `pkg/traceql/lexer.go` in `grafana/tempo`. The Loki documentation describes the backtick string; the Tempo documentation does not, and its lexer takes one since 2.0.

What differs from Datadog, said in the note where it applies:

- A selected value that holds a backtick ends the string early and breaks the query. A fixed value with a backtick next to a variable, ``service:($svc OR a`b)``, is manual (`LOG_SEARCH_UNSUPPORTED`, `SPAN_SEARCH_UNSUPPORTED`).
- All in LogQL: `.*` also matches logs without the label, where Datadog's `env:*` matches only logs that have the tag. In TraceQL a comparison with a missing attribute never matches, so All keeps only spans that have the attribute.
- A negated variable, `-$env`, becomes `!~`. With All selected it matches nothing, where Datadog's `-env:*` matches logs without the tag.
- `status` in LogQL: Loki's `detected_level` is lower case, so a fixed value is lowered. A variable keeps the letter case of its name, which Grafana needs to find it, and its match starts with `(?i)`.
- Loki refuses a stream selector whose only matchers can match an empty value, which `.*` does, so a variable never counts as the positive stream matcher: when no other matcher selects streams, `service_name=~".+"` is added (`LOG_STREAM_SELECTOR_ADDED`).
- TraceQL compares a span status, a duration and an HTTP status code as non-strings, and a regex matches strings only. No other form holds one value, several and All alike, so a variable on `status`, `@duration`, `@http.status_code` or `@http.response.status_code` is manual (`SPAN_SEARCH_UNSUPPORTED`). Any other span attribute is matched as a string, and the note says that the panel shows nothing if the attribute is a number on the spans.
- The variables list their values from Prometheus (`label_values`), as for metric panels, so a value that exists only in logs or spans is not offered.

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

The windows are what Perses fills in for every plugin. A dashboard gives each plugin `__range`, `__range_s` and `__range_ms`; `$__interval` and `$__rate_interval` are Prometheus plugin variables, and Loki would refuse them as written. `__range` is human readable ("6 hours") and `__range_s` can have decimals, which LogQL durations refuse, so the range window is `${__range_ms}ms`. With no per-step interval, a time series counts a fixed minute at each point. A stat panel's query covers the whole range at every point, so its calculation is `last`, not `mean`.

What the fixed minute does. The Loki plugin picks the step between points itself: the larger of the step the panel suggests from its width, 15 seconds, and the range divided by 10,000 points (`get-loki-time-series-data.ts`). The query cannot name that step in 0.7.1, so the window stays one minute whatever the step is. When points are more than a minute apart, logs between them are not counted. When they are closer, a log is counted in more than one point. The `EVENT_PANEL_INTERVAL` note says so. A `Table` asks for an instant query at the end of the range; `StatChart` and `BarChart` run a range query and take the last point.

A `LogsTable` shows what Loki returns for one `query_range` call. The plugin sends no `limit`, so Loki's own default applies (100 lines unless the Loki server sets another). No query names a data source: each uses the project's default `LokiDatasource`, as the metric panels use the default Prometheus one.

### Template variables in Perses

A Perses query holds `${name}`, not Grafana's `${name:regex}`:

```text
{service_name=~".+", deployment_environment=~`${env}`}
```

Perses does not fill a variable in the way Grafana does. Read on 2026-12-28 in `perses/shared` v0.55.1 (`components/src/utils/variable-interpolation.ts`, `dashboards/src/context/VariableProvider/VariableProvider.tsx`) and `perses/plugins` `loki/v0.7.1` (`get-loki-time-series-data.ts`, `get-loki-log-data.ts`); the variable page of the Perses documentation lists the same forms and formats:

- The Loki plugin runs `replaceVariables` over the query. It knows `$name`, `${name}` and `${name:format}`.
- With All selected and a `customAllValue` (the writer sets `.*`), the value becomes that text, and a format written in the query is applied to it like to any other value. `${env:regex}` turns `.*` into `(\.\*)`, which matches the two characters `.*` only. With Grafana's form, All would show nothing, and a negated variable everything.
- With no format, one text (the all value) is written as it is and a list of selected values as `(a|b)`. A variable that allows several values holds a list even when one is selected, so one value is `(web)`.
- Nothing is escaped without a format. A selected value is read as a regex: the dot in `eu.prod` matches any character, `a+b` no longer matches itself, and `c(d` leaves a regex Loki refuses. The `TEMPLATE_VARIABLE` note of a Perses panel says so. This is the same form and the same limit as the metric panels' `label=~"$name"`.

So for Perses: All, one value and several values are right for values without regex characters, a value with a dot also matches near misses, and a value with another regex character matches wrongly or breaks the query. The backtick string, the `(?i)` prefix on `status`, the added `service_name=~".+"` matcher and the All and negation differences from Datadog are as for Grafana. No Perses format gives both a working All and escaped values, so there is no better form to write.

`scripts/lint-dashboards.sh` pins the Loki and LogsTable archives with their checksums, so `make dashboards-lint` checks these panels. Tempo is not pinned, since no Perses panel uses it.

## Checks

- Conformance cases in `conformance/datadog-dashboard-events/`: widget in, targets, grade and note codes out. Each case also checks the Perses path: a log panel has the Grafana LogQL with Perses's windows, `${name}` for `${name:regex}` and a Loki query plugin, and a span panel is manual with `SPAN_PANEL_UNSUPPORTED`. A case can also pin the query as the snapshot stores it and words a note must hold.
- `TestGrafanaVariableFill` (`conformance/grafana_variable_fill_test.go`) takes every case target that holds a variable, checks that the rendered dashboard defines the variable under the same name, and fills it in the way Grafana's regex format does: All, one value, several, values with dots, a value with every character the format escapes, and values with quotes. Each result must still read as strings in the Loki and Tempo lexers (Go's `text/scanner`, then Prometheus's `strutil.Unquote` for Loki and `strconv.Unquote` for Tempo), compile as an anchored regex, match what was selected, and not match a near miss. It follows the sources named above. It is not a Grafana, a Loki or a Tempo.
- `TestPersesVariableFill` (`conformance/perses_variable_fill_test.go`) fills every Perses target that holds a variable the way Perses v0.55.1 does, for All, one value and several, and checks the same things. `TestPersesVariableFillWrittenOut` writes one case out by hand, with a dot, a plus sign and a parenthesis in the value to pin the limits the note states. `TestPersesRegexFormatBreaksAll` pins why Grafana's form is not used. They follow the Perses sources named above. They are not a Perses.
- `TestDashboardCorpusGrafana` pins the corpus written for Grafana only.
- When the cases were written, every target query in them, and every Loki and Tempo query of the corpus written for Grafana, was accepted by the lab's Loki 3.7.11 (`/loki/api/v1/query`, `/loki/api/v1/query_range`) and Tempo 2.10.10 (`/api/metrics/query`, `/api/metrics/query_range`), with `$__auto` and `$__range` filled in. On 2026-12-24 the template variable cases were checked the same way with `${name:regex}` filled in as Grafana would for All (`.*`) and for two values (`(web|api)`): all accepted. A selector with only `service_name=~".*"` was refused (HTTP 400), which is why the `.+` matcher is added. The panel JSON was not loaded into a Grafana instance. On 2026-12-24 the Perses output of every case and of the corpus passed `percli lint` with the Loki and LogsTable plugins, a Loki query with a field the schema does not allow failed it, and the lab's Loki accepted every Perses LogQL query with `${__range_ms}` filled in as 3600000. That lint and Loki check ran on the first version of the Perses panels, before the variable form changed to `${name}` on 2026-12-28; they were not run again. The Perses dashboards were not loaded into a Perses server, and no variable was filled in by a running Perses.
- That check on 2026-12-24 used values without a regex character, so it passed the double-quoted form that a dotted value breaks. The backtick form of 2026-12-28 was checked against the sources and by `TestGrafanaVariableFill` only: no query in that form was sent to a running Loki or Tempo, and no dashboard was loaded into Grafana.

## Not covered

- Span panels in Perses (no TraceQL metrics query plugin in Perses v0.55.1).
- Template variables in a quoted phrase or value, inside a value, in a key, in a range or comparison, in the group-by or the measure, and a bare variable among the values of a group.
- Template variables on a span status, duration or HTTP status code.
- A selected value that holds a backtick. In Perses, a selected value that holds a regex character.
- In Perses: a log time series whose window follows the step, a line limit on a log list, and a named Loki data source.
- Formulas over log or span queries, and Datadog's `group_by` limit and sort (Grafana's bar gauge shows 10).
- Span lists (`list_stream` over spans) and APM widgets (`trace_service`).
