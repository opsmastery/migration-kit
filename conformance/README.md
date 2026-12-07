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
  expr: "sum_over_time((sum(increase(http_requests{status=\"500\"}[1m])))[10m:1m]) > 100"
  warning_expr: "..."           # only when thresholds.warning is set
  grade: approximate            # approximate or manual; exact is refused (see below)
  notes: [COUNTER_ASSUMED, METRIC_NAME_UNMAPPED, TIME_AGG_SUBQUERY]
fixture: ...                    # optional, reserved: synthetic input series
expected_result: ...            # optional, reserved: expected alert output over the fixture
```

How a case is checked:

1. The runner builds the asset the way the Datadog reader does: it parses the query, sets the signal from the monitor type, and attaches the monitor options as raw JSON.
2. It runs `prometheus.WriteRules` and compares the rule expressions (critical, then warning), the final grade, and the codes of the notes the **writer** added. Notes compare as a set; the reader's own notes are tested in `internal/source/datadog`.
3. A manual case has no `expr`, and must produce no rule.
4. Unknown fields are rejected, so a typo cannot hide an expectation.

The expected expressions are written by hand from the mapping in `docs/design/promql-writer.md`, not copied from the writer's output. If a case fails, fix the writer, or argue the expectation in review; never regenerate the expectation.

`fixture` and `expected_result` are not evaluated yet. Fixture evaluation, which needs a PromQL engine, is planned with the parity work in M3. Until then no case may expect `exact`, and the runner refuses one.
