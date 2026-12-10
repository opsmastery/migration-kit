# Fixture evaluation in conformance

Status: implemented. Tier A (it decides when `exact` may be claimed).

## Problem

A conformance case pins the PromQL a Datadog query becomes, but not what that PromQL *does*. An expression can match the expected text while the expected text itself is wrong: for example, a subquery that reads one point too few, or a rate over a range too short to hold two samples. The case format reserved `fixture` and `expected_result` for this. Until they are evaluated, no case may expect `exact`.

## What a fixture proves

A fixture is a few synthetic series in the *target's* names and units, as Prometheus would store them. `expected_result` lists, for each output label set, the minutes at which the rule's condition holds. The reviewer works out those minutes by hand from **Datadog's** semantics for the source query, applied to the same numbers. The runner evaluates the generated rule expressions with the Prometheus engine, in process, and compares.

A passing case shows that, on that input, the translation alerts when and where Datadog would. It does not prove equivalence in general. That is why `exact` stays a per-shape claim, backed by cases, and is never inferred.

## Format

```yaml
fixture:
  interval: 1m            # sample spacing; default 1m
  minutes: 30             # evaluate at minutes 0..minutes-1; default 30
  series:                 # promtool notation: name{labels} values
    - 'svc_up{env="prod"} 1x9 0x20'
expected_result:
  critical:               # label set (without __name__) → minutes, as ranges
    '{}': "14-29"
  warning:                # only when the case has a warning_expr
    '{}': "12-29"
```

- Values use promtool's expanding notation (`1+1x10`, `_` for a missing sample, `stale`). It is parsed by Prometheus's own `parser.ParseSeriesDesc`.
- Minutes are written as `a-b` ranges and single minutes joined by commas. An empty string means the condition never holds for that label set. A label set missing from `expected_result` must never appear in the output.
- Evaluation is a range query at a one-minute step with a 5-minute lookback, the Prometheus default. The rule's `for:` is not applied: the result is the raw condition, which is what the threshold comparison means. `for:` is tested in `internal/parity`.

## Rules

1. `fixture` and `expected_result` come together, or not at all.
2. Each rule the case expects (critical, and warning when set) has an entry in `expected_result`.
3. `grade: exact` is refused unless the case has a fixture that passes. The writer still never emits `exact`: earning it for a shape is a later, separate change, and it will cite the cases that back it.
4. When a note on the case declares a difference from Datadog (for example `COUNTER_RANGE_WIDENED`), the expected result is the translation's behaviour, worked out by hand from that note. The comment gives both results: Datadog's, and the translation's.
5. Fixtures are synthetic. They are written by hand, never copied from a real estate or from a run of the writer.

## Engine

`promtest.Active(expr, series, interval, minutes)` reuses the in-memory storage that `promtest` already uses for generating `promtool test rules` inputs, so conformance needs no new dependency.
