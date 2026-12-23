# lang

Hand-written query parsers. The metric query parser turns a vendor query into an `ir.Expr` tree; the search parser turns log and span searches into a `lang.SearchExpr` tree. A query outside a parser's supported subset gets an error, never a guessed tree. The caller then grades the asset `manual` with a note.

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
- `change(...)`/`pct_change(...)` monitors, formulas with named queries. Log and trace-analytics monitor queries have their own parser (below); RUM, audit and event queries have none.

### Tree shapes

| Node | Shape |
| --- | --- |
| metric | `{kind: metric, name: "system.cpu.user", labels: {env: prod}, exclude: {host: [h1, h2]}}`; labels are nil for `{*}`; a value may hold `*` wildcards |
| keyword argument | `{kind: keyword, name: "interval", args: [{kind: string, value: "60m"}]}` |
| space aggregate | `{kind: aggregate, name: "sum", args: [metric, {kind: string, value: "host"}…]}`, where any args after the metric are the group-by keys |
| time aggregate | `{kind: aggregate, name: "avg", labels: {window: "last_5m"}, args: [expr]}` |
| function / method | `{kind: func, name: "rollup", args: [receiver, {kind: string, value: "sum"}, {kind: number, value: "60"}]}` |
| operator / threshold | `{kind: binary, name: ">", args: [lhs, {kind: number, value: "80"}]}` |

## Datadog log and span search (`datadogevents.go`)

```go
m, err := lang.ParseDatadogEventMonitor(`logs("service:web status:error").index("*").rollup("count").by("service").last("5m") > 100`)
e, err := lang.ParseDatadogSearch(`service:(web OR api) -env:dev @http.status_code:>=500 "timeout"`)
```

`ParseDatadogEventMonitor` reads `logs(...)` and `trace-analytics(...)` monitor queries: the search, `.index()`, `.rollup(method[, measure])`, `.by()`, `.last(window)` and the threshold. Any other query returns `lang.ErrNotEventMonitor`. Ported from the archived omk.

| Search syntax | Example |
| --- | --- |
| Terms, AND, OR, NOT, `-`, parentheses | `service:web env:prod`, `a OR b`, `-env:dev`, `NOT (a b)` |
| Values | `key:value`, `key:"two words"`, `key:(a OR b)`, `key:web-*` |
| Comparisons and ranges | `@http.status_code:>=500`, `@duration:[100 TO 200]` |
| Free text | `timeout`, `"connection refused"`, `time*` |
| Attributes | keys that start with `@` |

`ParseDatadogEventQuery` reads the same form without a window or threshold: the Datadog reader writes dashboard widget queries over logs and spans that way.

The LogQL writer is `internal/target/loki`, the TraceQL writer `internal/target/tempo`. See [docs/design/log-trace-monitors.md](../../docs/design/log-trace-monitors.md).

## Demo

```bash
make demo                                    # built-in examples
go run ./cmd/datadogq_demo 'sum:a{env:prod}'  # your own query
```
