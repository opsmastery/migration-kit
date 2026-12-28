# Design: dashboards (M2)

Status: implemented with M2. Tier A parts: the IR change, the formula parser, template variables in the PromQL writer, and the Perses writer.

## Problem

M1 treats a dashboard as a flat list of queries. A dashboard writer needs structure: panels with a type, a title, a position, one or more queries, and the formula that combines them; plus the dashboard's template variables. Writers must not read the vendor's raw JSON (ADR 0001), so the structure goes into the IR.

## IR change

`ir.Asset` gains two optional fields, filled only for dashboards:

```go
Panels    []Panel    // in reading order; group widgets nest
Variables []Variable // dashboard template variables
```

```go
type Panel struct {
    Title    string
    Type     PanelType      // timeseries | stat | table | toplist | heatmap | distribution | text | logs | group | unsupported
    Source   string         // the vendor's widget type, e.g. "query_value"
    Queries  []PanelQuery   // Name ("a", "b", or "q1"...) plus an ir.Query
    Formulas []string       // vendor formulas over query names; empty means "show every query"
    Unit     string         // UCUM-style unit when the vendor states one (percent "%", "By", "s")
    Text     string         // text panels
    Layout   *Layout        // x, y, width, height in the vendor's grid units, plus the grid width
    Panels   []Panel        // children of a group
    Grade    Grade
    Notes    []Note
}
type Variable struct { Name, Label string; Default string; Values []string }
```

`Asset.Queries` keeps the flat list of every query (the reader's grading, `mapping.Unmapped` and the assess counts use it). `Validate` checks panel grades and that every query name used by a formula exists.

Snapshots written before this change still load: the new fields are optional.

## Reader

The list endpoint has no widgets, so the reader fetches `GET /api/v1/dashboard/{id}` for each dashboard. For each widget:

| Datadog widget | Panel type | Queries |
|---|---|---|
| `timeseries` | timeseries | each request: classic `q` (split on top-level commas) or `queries[]` with `formulas[]` |
| `query_value` | stat | same; the request's `aggregator` is recorded in a note when it is not `avg` |
| `query_table` | table | same |
| `toplist` | toplist | `top(q, N, ...)` is unwrapped: the inner query is translated and `topk(N, ...)` applied |
| `heatmap`, `distribution` | heatmap, distribution | same; graded approximate at best |
| `note`, `free_text` | text | none; content copied |
| `group` | group | children |
| `log_stream` | logs | one log search; see [dashboard-log-span-panels.md](dashboard-log-span-panels.md) |
| anything else (`trace_service`, `hostmap`, `iframe`, `image`, `slo`, `alert_graph`, `funnel`, ...) | unsupported | none; manual placeholder with the widget type |

Queries with `data_source` `logs` or `spans` are written in monitor syntax and graded approximate; the Grafana writer translates them to LogQL and TraceQL metrics, and the Perses writer translates the log queries to LogQL and keeps span panels as text. See [dashboard-log-span-panels.md](dashboard-log-span-panels.md). Other data sources (rum, events) are kept with their signal and graded manual.

Template variables: a bare `$env` in a scope becomes `env:$env`, using the variable's `prefix`. A variable without a prefix makes the query manual.

## Formulas

`lang.ParseDatadogFormula(formula, names)` parses `100 * a / b`, `abs(a)`, `(a - b) / a` into an `ir.Expr` whose leaves are the named queries' trees. The PromQL writer then translates the whole tree, so vector matching, range push-down and grading are the same as for monitors. Functions inside formulas go through the writer's function table; unknown ones are manual.

## PromQL writer: template variables

A label value of the form `$name` is written as a regex matcher, `label=~"$name"`, so it works with multi-value and "All" (all value `.*`) in Grafana and Perses. It is graded approximate with `TEMPLATE_VARIABLE` noting that the dashboard tool substitutes the value. Conformance case: `conformance/datadog-promql/template-variable.yaml`.

## Grading

- A panel is graded like a monitor query: worst of its queries and formula. Text panels are exact. Unsupported widgets are manual.
- A dashboard is graded by its worst panel (`grade.Worst`), as M1 does for assets. `assess` also reports panel-level counts, because one iframe makes a whole dashboard manual.

## Writers

Both writers consume only IR and the translated PromQL.

**Grafana** (`internal/target/grafana`): dashboard JSON, `schemaVersion` 39, a `datasource` variable of type `prometheus`, one query variable per template variable (`label_values(<label>)`, include All, all value `.*`). Datadog's ordered layout is 12 columns wide; Grafana's is 24, so x and width double. Free layouts are scaled to 24 columns. Manual panels become text panels holding the original queries and the notes.

**Perses** (`internal/target/perses`): `kind: Dashboard` (Perses v1 API), panels with the core plugins `TimeSeriesChart`, `StatChart`, `Table`, `BarChart`, `LogsTable` and `Markdown`, queries `PrometheusTimeSeriesQuery` (and `LokiTimeSeriesQuery`, `LokiLogQuery` for log widgets, see [dashboard-log-span-panels.md](dashboard-log-span-panels.md)), variables `ListVariable` with `PrometheusLabelValuesVariable`, one `Grid` layout (24 columns). The Go SDK was checked and not used: it pulls in the whole Perses server module tree for types that are a few structs; the output is validated with `percli lint` from the same Perses release instead (v0.55.1).

## Units

Datadog `custom_unit` and `number_format.unit` map to Grafana units (`percent`, `bytes`, `s`, `ms`, `reqps`) and Perses formats (`percent`, `bytes`, `seconds`, `milliseconds`). Anything else is dropped with a `UNIT_DROPPED` note.

## Out of scope for M2

Conditional formats, markers and y-axis settings (dropped silently are display-only; they carry a `DISPLAY_OPTIONS_DROPPED` note when present), Perses panels over logs and spans, SLO widgets (need the SLO target, M5), dashboard links.
