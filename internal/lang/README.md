# lang

Hand-written query parsers. Each one turns a vendor query into an `ir.Expr` tree. A query outside a parser's supported subset gets an error, never a guessed tree. The caller then grades the asset `manual` with a note.

## Datadog metric queries (`datadogq.go`)

```go
expr, err := lang.ParseDatadogQuery("avg(last_5m):sum:system.cpu.user{env:prod} by {host} > 80")
```

A small lexer runs first. It keeps each `{...}` tag block as a single token, so the `:` inside `{key:value}` never reaches the parser. A recursive-descent parser then builds the tree.

### Supported

| Syntax | Example |
| --- | --- |
| Metric with tag filters | `system.cpu.user{host:a,env:prod}`, `system.cpu.user{*}` |
| Negated tag filters | `{!env:dev}`, `{-env:dev}`; several values on one key are all excluded |
| Wildcards in tag values | `{host:web-*}`, `{!region:eu-*}` |
| Keyword arguments | `forecast(m{*}, 'linear', 1, interval='60m', history='1w')` |
| Space aggregator | `sum:`, `avg:`, `min:`, `max:`, percentiles `p50:` … `p99:` |
| Group by | `sum:m{*} by {host,az}` |
| Methods | `.as_count()`, `.as_rate()`, `.rollup(sum, 60)`, `.fill(null)` |
| Functions | `abs`, `per_second`, `diff`, `top`, `timeshift`, `anomalies`, … (see `ddFunctions`) |
| Arithmetic | `+ - * /` with normal precedence, parentheses, numbers |
| Monitor prefix | `avg(last_5m):`, also `sum`, `min`, `max`, `last`; windows `last_<n><s\|m\|h\|d\|w>`, and `next_<n><unit>` for forecasts |
| Threshold | `> >= < <= == !=` followed by a number, which may be negative |

### Not yet supported (returns an error)

- Bare (`production`), tag-presence (`host:*`), key-wildcard (`ho*:a`) and boolean (`AND`/`OR`/`IN`) tag filters.
- The same tag key given more than once, or both required and excluded.
- `change(...)`/`pct_change(...)` monitors, log/trace/event queries, formulas with named queries.

### Tree shapes

| Node | Shape |
| --- | --- |
| metric | `{kind: metric, name: "system.cpu.user", labels: {env: prod}, exclude: {host: [h1, h2]}}`; labels are nil for `{*}`; a value may hold `*` wildcards |
| keyword argument | `{kind: keyword, name: "interval", args: [{kind: string, value: "60m"}]}` |
| space aggregate | `{kind: aggregate, name: "sum", args: [metric, {kind: string, value: "host"}…]}`, where any args after the metric are the group-by keys |
| time aggregate | `{kind: aggregate, name: "avg", labels: {window: "last_5m"}, args: [expr]}` |
| function / method | `{kind: func, name: "rollup", args: [receiver, {kind: string, value: "sum"}, {kind: number, value: "60"}]}` |
| operator / threshold | `{kind: binary, name: ">", args: [lhs, {kind: number, value: "80"}]}` |

## Demo

```bash
make demo                                    # built-in examples
go run ./cmd/datadogq_demo 'sum:a{env:prod}'  # your own query
```
