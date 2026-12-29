# opsmk prune

Reads a snapshot and a usage export, and writes a new snapshot in which every asset unused for longer than `--idle-days` is graded `retire`, with a note giving the evidence. `opsmk translate` then lists retired assets for sign-off and does not translate them.

```bash
opsmk prune -i snapshot.json --usage usage.csv -o snapshot.pruned.json
opsmk translate -i snapshot.pruned.json -o migration
```

| Flag | Default | Meaning |
|---|---|---|
| `-i, --input` | `snapshot.json` | Snapshot from `opsmk extract` |
| `--usage` | none | Usage CSV |
| `--idle-days` | 90 | Idle period in days |
| `--now` | `SOURCE_DATE_EPOCH` or today | Reference date, `YYYY-MM-DD` |
| `-o, --out` | `snapshot.pruned.json` | Where to write the marked snapshot |

The usage CSV has `asset_id,last_used` or `kind,id,last_used[,source]` columns. A source that names a vendor (`datadog:...`, `dynatrace:...`, as `tvt usage` writes it) must name the snapshot's, or prune stops. An asset with no row is never retired: no evidence, no retirement. An asset that a kept asset uses (a monitor behind an SLO, a composite monitor or a dashboard alert widget) is kept with a `KEPT_FOR_DEPENDENT` note, even when it is idle. An empty `last_used` means no use was seen. `tvt usage` (Telemetry Value Tracker) writes this file: `--source datadog` for monitors, dashboards and SLOs, `--source dynatrace` for Dashboards. See the [prune guide](../guides/prune.md).

The format of the file `tvt usage` writes is held by a test on both sides. tvt keeps one golden file per vendor, written by its real command, and this repository keeps a copy of each in `testdata/contract/tvt-usage/` and runs the reader on it. `scripts/sync-tvt-contract.sh` refreshes the copies. See [the folder's README](../../testdata/contract/tvt-usage/README.md).
