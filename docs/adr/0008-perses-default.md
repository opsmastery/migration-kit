# 0008. Perses is the default dashboard target

Status: accepted, 2026-12-10

## Context

The spec left one question open: should translated dashboards default to Perses (an open CNCF standard for dashboards as code) or to Grafana JSON (the larger install base)? Both writers exist and pass their checks: Perses dashboards pass `percli lint`, and Grafana dashboards import into the lab Grafana. Until now `opsmk translate` wrote both formats every time, which doubled the files to review in a migration repo.

## Decision

`opsmk translate` writes Perses dashboards by default. `--dashboards grafana` writes Grafana JSON only, and `--dashboards both` writes both. The Perses rendering names the files in both formats, so the names match.

## Consequences

- A migration repo holds one dashboard format unless it asks for two. `opsmk check` validates whichever of `perses/` and `grafana/` is present.
- Without `--dashboards`, a folder whose manifest shows that an earlier run wrote Grafana dashboards keeps the formats it holds, and translate says so. The manifest (`.opsmk-generated.json`) is the record of what opsmk wrote, so a migration repo commits it. Grafana files it does not record (perhaps hand-made) are left alone, and a warning reports them on every run that does not write Grafana. Translate refuses to replace any file the manifest does not record unless `--force` is given, so a hand-made dashboard is never overwritten by accident. Upgrading opsmk therefore never deletes a migration repo's Grafana dashboards. An explicit `--dashboards` that drops a format removes that format's files, as translate removes any other stale output it generated.
- Grafana users add `--dashboards grafana`. Perses can also import Grafana JSON, so a team can change its mind later without re-extracting.
