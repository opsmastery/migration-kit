# Design: prune follows dependencies

Status: built, 2026-12-12. Tier A.

## Problem

`opsmk prune` judged each asset on its own usage. A monitor that nobody is notified by can still be the input of a monitor SLO, a member of a composite monitor, or the source of a dashboard's alert widget. Retiring it breaks the asset that uses it, which may be in daily use. The reader dropped all three references, so prune could not see them.

## Decision

1. **The IR records references.** `ir.Asset.DependsOn` lists the opsmk ids of other assets the asset uses, sorted, without repeats. It may name an asset the snapshot does not hold (a deleted monitor); prune ignores those. `ir.Snapshot.DependenciesRecorded` says the reader filled it in, so an older snapshot is recognised.
2. **The Datadog reader fills it.**
   - Monitor SLO: `monitor_ids`.
   - Composite monitor: every monitor id in its query (`300003 && !300004`).
   - Dashboard: `alert_id` on `alert_graph` and `alert_value` widgets, and `slo_id` on `slo` widgets, inside groups too.
3. **Prune keeps what kept assets use.** After the usage threshold picks candidates, `prune.KeepDependencies` walks from every asset that is not a candidate (used, or with no evidence) through `DependsOn`. A candidate it reaches is kept and walked in turn, so chains hold: a used dashboard keeps its SLO widget's SLO, which keeps its monitors. Assets are walked in snapshot order, so output is the same every run.
4. **Nothing is kept silently.** A kept asset gets a `KEPT_FOR_DEPENDENT` note naming the asset that uses it. The prune summary lists them. A snapshot without `dependenciesRecorded` gets a warning telling the user to extract again.

## Not covered

- Candidates that only use each other (a stale dashboard and the monitor only it shows) retire together. That is intended.
- `manage_status` (monitor summary) widgets select monitors by a search query, not by id. They are not followed.
- References from outside the snapshot (a Terraform module, a runbook link, a synthetic test) are not seen.
- `opsmk assess` applies the same rule to its retire count.
