# Conformance suite

A corpus of cases that pin down what each translation means. A grade of `exact` is only allowed for a query shape that has a passing case here.

Each case holds: the source query (vendor and language), the expected output query, a small fixture time series, the expected result over that fixture, and the expected grade with its note. Cases are plain files so they can be reviewed in pull requests and reused by other tools.

Fixtures are synthetic. Nothing here may come from a real estate.

## Datadog monitors to PromQL (`datadog-promql/`)

One YAML file per case. `go test ./conformance/...` runs them all.

```yaml
name: "Counter summed over a window with as_count"   # unique
source:
  query: "sum(last_10m):sum:http.requests{status:500}.as_count() > 100"
  monitor:                      # optional
    type: "metric alert"        # default; "log alert" etc. set the signal
    thresholds: {critical: 100, warning: 80}
    notify_no_data: true
expected:
  expr: "sum_over_time((sum(rate(http_requests{status=\"500\"}[4m]) * 60))[10m:1m]) > 100"
  warning_expr: "..."           # only when thresholds.warning is set
  grade: approximate            # approximate or manual; exact is refused (see below)
  notes: [COUNTER_ASSUMED, COUNTER_RANGE_WIDENED, METRIC_NAME_UNMAPPED, TIME_AGG_SUBQUERY]
fixture:                        # optional: synthetic input, in the target's names and units
  interval: 15s                 # sample spacing, default 1m
  minutes: 30                   # evaluated at minutes 0..29, default 30
  series:                       # promtool notation
    - 'http_requests{status="500"} 0+1.25x39 54.75+6x80'
expected_result:                # with fixture: minutes each output label set holds
  critical:
    '{}': "13-29"
  warning: ...                  # when warning_expr is set
```

How a case is checked:

1. The runner builds the asset the way the Datadog reader does: it parses the query, sets the signal from the monitor type, and attaches the monitor options as raw JSON.
2. It runs `prometheus.WriteRules` and compares the rule expressions (critical, then warning), the final grade, and the codes of the notes the **writer** added. Notes compare as a set; the reader's own notes are tested in `internal/source/datadog`.
3. A manual case has no `expr`, and must produce no rule.
4. Unknown fields are rejected, so a typo cannot hide an expectation.

The expected expressions are written by hand from the mapping in `docs/design/promql-writer.md`, not copied from the writer's output. If a case fails, fix the writer, or argue the expectation in review; never regenerate the expectation.

5. With a `fixture`, the runner evaluates each generated rule with the Prometheus engine, in process, at every minute. It compares the minutes each output label set (without `__name__`) holds the condition against `expected_result`. Work those minutes out by hand from **Datadog's** semantics for the source query, and show the arithmetic in a comment. The rule's `for:` is not applied.

A case may expect `exact` only if it has a fixture that passes. The writer does not emit `exact` yet. See [docs/design/fixture-evaluation.md](../docs/design/fixture-evaluation.md).

## Datadog log monitors to LogQL (`datadog-logql/`) and trace-analytics monitors to TraceQL (`datadog-traceql/`)

One YAML file per case. `go test ./conformance/...` runs them.

```yaml
name: "Error log count by service, with a warning level"   # unique
source:
  query: 'logs("service:checkout status:error").index("*").rollup("count").by("service").last("5m") > 100'
  monitor:                      # optional
    thresholds: {critical: 100, warning: 50}
    notify_no_data: false
expected:
  expr: 'sum by (service_name) (count_over_time({service_name="checkout"} | detected_level="error" [5m])) > 100'
  warning_expr: '...'           # only when thresholds.warning is set
  grade: approximate            # approximate or manual
  notes: [LOG_LABELS_ASSUMED]   # writer notes, compared as a set
```

A TraceQL case has `search` and `metrics` (the TraceQL metrics query in the note) where a LogQL case has `expr` and `warning_expr`, and its grade is always `manual`: Tempo has no alerting ruler, so a trace-analytics monitor gets no rule.

The runner builds the asset the way the Datadog reader does, runs `loki.WriteRules` or `tempo.TranslateMonitor`, and compares the output, the grade and the writer's note codes. These cases have no fixture: there is no LogQL or TraceQL engine in the build, so no case may expect `exact`. The expectations are written by hand from [docs/design/log-trace-monitors.md](../docs/design/log-trace-monitors.md). When they were written, every query in them was accepted by Loki 3.7.11 (`/loki/api/v1/format_query`) and Tempo 2.10.10 (`/api/search`, `/api/metrics/query_range`).

## Datadog dashboard widgets over logs and spans (`datadog-dashboard-events/`)

One YAML file per widget:

```yaml
name: "A span count query value is an instant TraceQL metrics query"
source:
  template_variables:  # optional: the dashboard's, as the Datadog API returns them
    - {name: env, prefix: env}
  widget:            # the widget definition as the Datadog API returns it
    type: query_value
    requests: [...]
expected:
  grade: approximate
  unit: s            # optional: the Grafana panel unit
  query: 'trace-analytics("service:frontend @duration:>1s").rollup("count")'   # optional: the first query as the snapshot stores it
  targets:           # none for a manual case
    - datasource: tempo   # loki or tempo
      instant: true
      expr: '{ resource.service.name = "frontend" && duration > 1s } | count_over_time()'
  notes: [EVENT_QUERY, SPAN_ATTRIBUTES_ASSUMED, EVENT_PANEL_WHOLE_RANGE]
  note_text:         # optional: words a note of that code must hold
    SPAN_ATTRIBUTES_ASSUMED: "resource.service.name"
```

The runner reads the widget with the Datadog reader (`datadog.DashboardAsset`), translates it with the Grafana `Events` hook, and compares the targets, the grade and the note codes in order. It also renders the Grafana panel, checks the Perses path (the same LogQL with Perses's windows, `${name}` for `${name:regex}` and a Loki query plugin, or for a span panel manual with `SPAN_PANEL_UNSUPPORTED`), and checks that without a hook the panel is manual text with `EVENT_PANEL_AS_TEXT`. No case may expect `exact`. When the cases without a template variable were written, every target in them was accepted by Loki 3.7.11 (`/loki/api/v1/query`, `/loki/api/v1/query_range`) and Tempo 2.10.10 (`/api/metrics/query`, `/api/metrics/query_range`), with `$__auto` and `$__range` filled in.

A target with a template variable holds `${name:regex}` in a backtick string. `TestGrafanaVariableFill` fills each one in the way Grafana's regex format does (All, one value, several, values with regex characters and quotes) and checks that the result still reads as strings in the Loki and Tempo lexers, compiles as a regex, and matches what was selected. It follows the Grafana, Loki and Tempo sources read on 2026-12-28; the filled-in queries were not sent to a running Loki or Tempo. `TestPersesVariableFill` does the same for the Perses path, where the variable is `${name}` and Perses v0.55.1 fills it in without escaping; `TestPersesVariableFillWrittenOut` writes one case out by hand for All, one value, several, and values with a dot, a plus sign and a parenthesis. See [docs/design/dashboard-log-span-panels.md](../docs/design/dashboard-log-span-panels.md).

## Datadog SLOs to OpenSLO (`datadog-openslo/`)

One YAML file per case; the file name is used as the SLO id. `go test ./conformance/...` runs them; with `OSLO` set to the `oslo` CLI (`scripts/install-oslo.sh`), each output is also checked with `oslo validate` (`make slo-check` does both).

```yaml
name: "Total minus errors becomes bad over total"   # unique
source:
  slo:                          # the Datadog SLO, as the API returns it
    name: "Checkout availability"
    type: metric                # metric, monitor or time_slice
    tags: ["service:checkout"]  # optional
    query:
      numerator: "sum:http.hits{service:checkout}.as_count() - sum:http.errors{service:checkout}.as_count()"
      denominator: "sum:http.hits{service:checkout}.as_count()"
    thresholds:
      - {target: 99.9, timeframe: 30d, warning: 99.95}
expected:
  grade: approximate            # approximate or manual
  notes: [COUNTER_ASSUMED, COUNTER_RANGE_WIDENED, METRIC_NAME_UNMAPPED, SLO_RATIO_FROM_INCREASE]
  files:                        # one per supported timeframe; none when manual
    - name: opsmk-datadog-<file name>-30d
      service: checkout
      bad: 'sum(rate(http_errors{service="checkout"}[4m]) * 60)'   # or good:
      total: 'sum(rate(http_hits{service="checkout"}[4m]) * 60)'
      window: 30d               # a rolling window
      objectives: {target: 0.999, warning: 0.9995}
```

The runner builds the asset as the reader does, runs `openslo.Translate`, and compares the grade, the writer's note codes (as a set), and each document's name, service, queries, window and objectives. It also checks that the ratio is not a counter, that budgeting is `Occurrences`, and that every query parses as PromQL. Expectations are written by hand from [docs/design/slo-openslo.md](../docs/design/slo-openslo.md).

