# Datadog query parser examples

These are synthetic examples. `internal/lang/datadogq_test.go` holds the full expected trees.

## Parsed

```
system.cpu.user{host:host1}
sum:system.cpu.user{env:prod} by {host,az}
p95:trace.http.request{*}
sum:http.requests{*}.as_count().rollup(sum, 60)
top(avg:a{*} by {host}, 10, 'mean', 'desc')
(sum:errors{*} - sum:retries{*}) / sum:requests{*} * 100
avg(last_5m):avg:system.cpu.user{env:prod} by {host} > 80
```

Tree for `avg(last_1h):sum:system.cpu.user{host:host1} > 80`:

```json
{
  "kind": "binary",
  "name": ">",
  "args": [
    {
      "kind": "aggregate",
      "name": "avg",
      "labels": { "window": "last_1h" },
      "args": [
        {
          "kind": "aggregate",
          "name": "sum",
          "args": [
            { "kind": "metric", "name": "system.cpu.user", "labels": { "host": "host1" } }
          ]
        }
      ]
    },
    { "kind": "number", "value": "80" }
  ]
}
```

## Rejected (asset stays manual with a QUERY_PARSE_ERROR note)

```
avg:sum:system.cpu.user{host:host1}      # not Datadog syntax
last_1h:sum:system.cpu.user{*}           # window without agg(...)
sum:system.cpu.user{!env:prod}           # negated filter
sum:system.cpu.user{host:web-*}          # wildcard filter
sum:system.cpu.user                      # missing tag block
```
