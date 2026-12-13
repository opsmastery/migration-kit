# 0009. When a translation may be graded exact

Status: accepted, 2026-12-12

## Context

A grade of `exact` promises that the translated asset behaves the same as the original. `docs/design/fixture-evaluation.md` made `exact` require a passing fixture, and left open which shapes, if any, earn it. On the synthetic corpus 0 assets are exact.

Working through the shapes the writer produces, every Datadog metric query depends on something the translation cannot see:

- **Datadog rolls up before it aggregates.** A monitor reads points that Datadog has already rolled up to an interval it picks for the window (with `avg` unless the query says otherwise). `max(last_5m):max:x > 90` is the maximum of rolled-up averages, not of raw samples. PromQL reads raw samples. The two agree only when each Datadog bucket holds one sample.
- **The target resamples.** A time aggregation becomes a subquery at the rule step (`TIME_AGG_SUBQUERY`), and counter reads cover at least four sample intervals (`COUNTER_RANGE_WIDENED`). Both depend on the scrape or export interval, which is a property of the user's pipeline, not of the query.
- **Rollup buckets are clock-aligned in Datadog and not in PromQL** (`ROLLUP_ALIGNMENT`).
- **A mapped metric is a different measurement.** The OTel metric is computed by another agent, at another interval, sometimes with different semantics (PostgreSQL backends against connections).

A fixture proves the translation on one input with one sample interval. It cannot prove the general case for any of these shapes.

## Decision

1. A translated **query** is never graded `exact`. The best a query earns is `approximate`, with notes that say what differs.
2. `exact` is kept for assets that carry no query semantics: text and note panels (already exact), and in future, structural items such as a dashboard variable list copied verbatim.
3. Fixtures stay what they are now: evidence that a shape behaves as its notes say, checked by hand against Datadog's semantics. They raise confidence in `approximate`; they do not change the grade.
4. Parity, not the grade, is the proof for a query. `opsmk parity alerts` and `opsmk parity panels` compare the old and new behaviour on the user's own data over the dual-write window. A migration signs off on parity results.

## Consequences

- The fidelity report keeps showing 0 exact monitors. The README, the site and `docs/limitations.md` say why, instead of implying exact grades are coming.
- `ir.GradeExact` stays in the IR for non-query assets, and the conformance runner keeps refusing `grade: exact` without a passing fixture.
- If a later source or target makes Datadog's rollup interval known and controllable (for example a query that pins `.rollup(avg, 60)` against a target scraped every 60 s with aligned evaluation), this ADR is revisited with that shape and its fixtures.
