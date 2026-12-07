# Conformance suite

A corpus of cases that pin down what each translation means. A grade of `exact` is only allowed for a query shape that has a passing case here.

Each case holds: the source query (vendor and language), the expected output query, a small fixture time series, the expected result over that fixture, and the expected grade with its note. Cases are plain files so they can be reviewed in pull requests and reused by other tools.

Fixtures are synthetic. Nothing here may come from a real estate.

Planned: format and first cases in M1.
