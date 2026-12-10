# Counter range independent of the step

Status: implemented. Tier A (it changes the PromQL for every counter query).

## Problem

The writer reads counters with `rate(x[R])` and `increase(x[R])`, and gauges with `deriv(x[R])` and `delta(x[R])`. Until now `R` was the step (`--step`, default 1m). Each of these functions needs at least two samples inside `(t-R, t]`. When a series gets one sample a minute, a 1m range holds one sample, and the function returns nothing. One sample a minute is the OTel SDK's default export interval and the hostmetrics receiver's default collection interval, so it is the common case for an OTel-fed Prometheus. Fixture evaluation showed it directly: the `.as_count()` case produced no output at all with 60s samples. The only workaround was `--step 4m`, which also coarsened every subquery.

## Decision

A new option, `--sample-interval` (`Options.SampleInterval`), says how often the target receives each series: the scrape interval, or the OTLP export interval. The default is **1m**.

The range for the functions above is:

```
R = max(base, 4 × sample interval)
```

Here `base` is the step, or the `rollup()` interval when the query sets one. Four samples is the common rule (Grafana's `$__rate_interval` uses the same factor). It tolerates one missed or late sample.

When `R` is wider than `base`, the value is converted back to what Datadog computes per `base`:

| Read | Before | Now, when R > base |
|---|---|---|
| count (`.as_count()`, `read: increase`) | `increase(x[base])` | `rate(x[R]) * base_seconds`: the count per base interval, averaged over R |
| rate (`.as_rate()`, `per_second`, `read: rate`) | `rate(x[base])` | `rate(x[R])`: already per second |
| `diff` | `delta(x[base])` | `delta(x[R]) * base / R` |
| `per_second` on a known gauge | `deriv(x[base])` | `deriv(x[R])`: already per second |

The note `COUNTER_RANGE_WIDENED` says that the read covers `R`, and why. It also says that a burst shorter than `R` is spread across `R`, so a spike reaches a threshold later and lower than in Datadog. Grades do not change: these reads were already approximate.

When `R` equals `base`, the output is the same as before. With `--sample-interval 15s` and the default step, `R` is 1m.

## Panel parity

`opsmk parity panels` compares a translated panel query with the Datadog query point by point. A widened read is the per-step value averaged over `R`, while Datadog reports each step on its own. On a bursty series the two then differ around every burst, by design, and the panel would fail. So for a target that is one widened counter read, `rate(x[R])` or `rate(x[R]) * step` (the step in seconds) under `sum` aggregations (`PanelTarget.Range`), from a plain query (or a formula that is one query name) with no `.rollup()` of its own or one at the step, the Datadog side is averaged the same way: the query is pinned to the step with `.rollup(sum|avg, step)`, each point becomes the mean of the `k = R / step` steps ending at it (a step with no point counts as zero, as Datadog omits empty intervals; every step whose window holds a point gets one, so the steps after a burst are compared too), and the query starts `k - 1` steps before the window so the first points have their full range. The report names the range in `datadogSmoothedOver`. Any other target with a widened read (a ratio or other formula, a gauge mix, a query with its own rollup interval, or a `--step` that does not divide `R`) is unproven, with the reason: the mean of a ratio or of a gauge mix is not what PromQL computes, so a point-by-point comparison would fail by design. This proves the translation computes what the note says. It does not hide the difference itself: the note still tells the user that bursts are spread over `R`.

## Not changed

- Gauge rollups (`avg_over_time` and friends) work with one sample in the range, so they keep the rollup interval.
- Subqueries keep the step.
- `sum(last_N)` of a count could be written as `increase(x[N])`. That is a separate simplification.

## Tests

- Conformance cases with counters are rewritten by hand for the 1m default.
- One case sets `sample_interval: 15s` and keeps the old shape.
- A fixture with 60s samples proves that the `.as_count()` monitor now fires, at the minute Datadog's arithmetic gives for that input.
