# Prune what nobody uses

`opsmk prune` grades an asset `retire` when its usage evidence says nobody has used it for longer than `--idle-days` (90 by default). `opsmk translate` then lists retired assets for sign-off and does not translate them. An asset with no evidence is never retired. Neither is an asset that a kept asset depends on: a monitor that a used SLO is computed from, a member of a kept composite monitor, or a monitor a used dashboard shows ([design](../design/prune-dependencies.md)).

## 1. Get usage evidence

For Datadog, [Telemetry Value Tracker](https://github.com/opsmastery/tvt) writes the file:

```sh
export DD_API_KEY=... DD_APP_KEY=...   # DD_SITE for a site other than datadoghq.com
tvt usage --source datadog --out vendor-usage.csv --gaps
```

The application key needs `monitors_read`, `dashboards_read` and `slos_read`, and `audit_logs_read` for dashboards and SLOs. The account needs Audit Trail enabled. What each asset's `last_used` comes from:

| Asset | Evidence |
| --- | --- |
| Monitor | Alerting now, or its last state change |
| Dashboard | Its last view in a browser (Audit Trail) |
| SLO | An SLO alert firing now, its last view, or the last view of a dashboard that shows it |

An asset tvt has no evidence for gets no row, and `--gaps` lists each with the reason. Without `audit_logs_read`, that is every dashboard and every SLO.

Any other export works too, as a CSV with a header of `kind,id,last_used[,source]` (Datadog ids; kinds `monitor`, `dashboard`, `slo`) or `asset_id,last_used` (ids as opsmk writes them). An empty `last_used` means no use was seen.

## 2. Mark the snapshot

```sh
opsmk prune -i snapshot.json --usage vendor-usage.csv --idle-days 90 -o snapshot.pruned.json
opsmk translate -i snapshot.pruned.json -o out/
```

Each retired asset carries the note `RETIRE_UNUSED` with how long ago it was last used. Use `--now YYYY-MM-DD` to rerun against a fixed date.

## Before you sign off

- **History must cover the idle period.** Audit Trail records only from when it was enabled. Until then, an asset that was not viewed has the start of history as its `last_used`, so nothing is retired before history is as long as `--idle-days`.
- **Some use is invisible.** Views through shared or public links, embeds and API keys are not in Audit Trail. A monitor that never changes state may still route pages. Retirement is a proposal: an owner signs off every asset.
- **Keep the evidence.** Commit the usage CSV next to the pruned snapshot, so the migration pull request shows why each asset was retired.

## Dynatrace

`tvt usage --source dynatrace` writes the same CSV for Dynatrace dashboards, with `dynatrace:query-log-view` in the source column. `opsmk prune` reads those rows for a snapshot from `opsmk extract --source dynatrace`: a row's `id` is the Dashboard's document id, which is the id in the asset's name (`dynatrace-dashboard-<id>`).

```sh
opsmk extract --source dynatrace -o snapshot.json
tvt usage --source dynatrace --out vendor-usage.csv
opsmk prune -i snapshot.json --usage vendor-usage.csv -o snapshot.pruned.json
```

What to expect today:

- tvt writes a row only for a Dashboard the query log shows opened, and the log it reads covers 30 days. With the default `--idle-days 90`, a fresh usage file therefore proposes nothing: it shows which Dashboards are in use. A Dashboard is proposed only when its row is older than the threshold, for example from a usage file you kept.
- A Dashboard with no row is not proposed. No row means no evidence, not no use.
- Anomaly detectors, SLOs and Notebooks get no row, so they are never proposed.
- A pruned Dynatrace snapshot cannot be translated yet: `translate` refuses a Dynatrace snapshot. `assess` sizes it, and takes the same `--usage` file.

A usage file from another vendor than the snapshot's is refused. A row whose source starts with `datadog:` or `dynatrace:` must name the snapshot's vendor.
