# Design: Datadog log and trace-analytics monitors to LogQL and TraceQL

Status: accepted, 2026-12-22. Scope: the log and trace-analytics monitors that were graded manual with `QUERY_NOT_METRIC`. Ported from the archived `opsmastery/omk`, which had this translation before the move to migration-kit.

## Goal

`opsmk translate` writes each Datadog log monitor as a Loki alerting rule in LogQL, in `loki/datadog-log-monitors.rules.yaml`, graded and noted like any other monitor. Each trace-analytics monitor is translated to TraceQL and graded manual, because Tempo has no alerting ruler. The note gives the TraceQL to build the alert on.

Dashboard widgets that read logs or spans are not part of this change. A later change translates them for Grafana: see [dashboard-log-span-panels.md](dashboard-log-span-panels.md).

## Parsing

`lang.ParseDatadogEventMonitor` reads the monitor form both monitor types share:

```text
logs("<search>").index("<index>", ...).rollup("<method>"[, "<measure>"]).by("<facets>").last("<window>") <cmp> <threshold>
trace-analytics("<search>").rollup(...).by(...).last(...) <cmp> <threshold>
```

`lang.ParseDatadogSearch` reads the search syntax: terms joined by white space or `AND`, `OR`, `NOT` and `-`, parentheses, `key:value`, `key:(a OR b)`, `key:[lo TO hi]`, `key:>n`, `"phrases"`, `*` wildcards and free text. Keys that start with `@` are attributes. The search tree lives in `lang`, not in `ir`: it is a vendor's search language, and the writers parse the query text again, as the panel writer does for metric queries.

The reader grades a parsed log or trace-analytics query approximate with `QUERY_PARSED_UNVERIFIED`, like a parsed metric query. A query that does not parse is manual with `QUERY_PARSE_ERROR`. An `apm alert` reads traces but is a metric query; it keeps `QUERY_NOT_METRIC` as before.

## Logs: where the fields are

opsmk's dual-write sends logs to Loki over OTLP (`/otlp/v1/logs`). Loki then indexes a few resource attributes as stream labels and keeps every other attribute as structured metadata, with dots turned into underscores. The writer follows that layout:

| Datadog | LogQL | Where it is in Loki |
|---|---|---|
| `service:web` | `{service_name="web"}` | stream label (default index label) |
| `env:prod` | `{deployment_environment="prod"}` | stream label (default index label) |
| `host:web-1` | `\| host_name="web-1"` | structured metadata |
| `status:error` | `\| detected_level="error"` | structured metadata (Loki's detected level), value lower-cased |
| `@http.status_code:>=500` | `\| http_status_code >= 500` | structured metadata |
| other tag `team:x` | `\| team="x"` | assumed label or structured metadata (`LOG_TAG_ASSUMED_FIELD`) |
| free text `timeout` | `\|~ "(?i)timeout"` | line filter (`LOG_FREE_TEXT_LINE_FILTER`) |

omk read attributes with `| json`. That is not used here: on a line that is not JSON the parser sets `__error__`, and Loki then refuses the metric query. Logs that reach Loki some other way need a parser stage, and the `LOG_ATTRIBUTE_FIELD` note says so.

LogQL needs one positive stream matcher. When the search has none, `service_name=~".+"` is added (`LOG_STREAM_SELECTOR_ADDED`).

## Logs: the aggregate

| Datadog rollup | LogQL |
|---|---|
| `count` | `sum by (...) (count_over_time(<query> [<window>]))` |
| `cardinality`, `@a` | `count by (...) (sum by (..., a) (count_over_time(<query> \| a!="" [<window>])))` (`LOG_UNIQUE_COUNT`) |
| `sum`, `min`, `max`, `@m` | `<agg> by (...) (<agg>_over_time(<query> \| unwrap m \| __error__="" [<window>]))` |
| `avg`, `median`, `pcNN`, `@m` | the per-stream value combined with `avg` or `max` (`LOG_PER_STREAM_COMBINED`) |
| anything else | manual (`LOG_ROLLUP_UNSUPPORTED`) |

The window is the monitor's `.last()` window. The rule is the metric query with the monitor's comparison and threshold, plus a `_warning` rule when the monitor has a warning threshold. Labels and annotations match the Prometheus rule file (`severity`, `opsmk_source`, `opsmk_source_id`, `opsmk_grade`, `summary`, `opsmk_notes`), so `opsmk check` ties each rule to the report.

What stays approximate:

- `count_over_time` returns no series when no line matches. A monitor with `<` or `<=` therefore does not fire when the logs stop entirely, where Datadog counts 0 (`LOG_NO_LINES_NO_SERIES`).
- `notify_no_data` gets no `absent_over_time()` rule (`NO_DATA_ALERT_NOT_TRANSLATED`), as for metric monitors.
- Log indexes have no Loki equivalent and are ignored (`LOG_INDEX_IGNORED`).
- OR between different keys, and NOT over a group, have no single LogQL pipeline: manual (`LOG_SEARCH_UNSUPPORTED`).

## Traces

The span search becomes a TraceQL span set: `service`, `env`, `host` and `version` become `resource.` attributes, `resource_name` the span `name`, `@duration` the `duration` intrinsic (a bare number is nanoseconds), `status:error` `status = error`, and other `@` attributes `span.` attributes. A status code wildcard such as `5*` becomes the range 500 to 599: OpenTelemetry records status codes as integers, and a regex never matches an integer attribute. Free text and `operation_name` have no TraceQL equivalent and are manual.

Tempo has no ruler, so a trace-analytics monitor gets no rule and is graded manual with `TRACE_MONITOR_NO_RULER`. The note carries the TraceQL metrics query to alert on in Grafana: `| count_over_time()` for `count`, and `| quantile_over_time(duration, q)` for `median` and `pcNN` of `@duration`. A duration threshold is converted from nanoseconds to seconds (`SPAN_DURATION_SECONDS`). The report shows no translation for the monitor, since it is manual.

## How the output is checked

There is no LogQL or TraceQL engine in the build, so no case is graded exact and there is no fixture evaluation. The conformance cases in `conformance/datadog-logql/` and `conformance/datadog-traceql/` pin the output text, grade and notes. When this was written, every query in them and in the synthetic corpus's Loki rule file was sent to the lab's Loki 3.7.11 (`/loki/api/v1/format_query`) and Tempo 2.10.10 (`/api/search`, `/api/metrics/query_range`), and all were accepted. `opsmk check` reads the Loki rule file's structure and ties its rules to the report, but cannot parse LogQL.
