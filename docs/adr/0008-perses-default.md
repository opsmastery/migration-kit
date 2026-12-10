# 0008. Perses is the default dashboard target

Status: accepted, 2026-12-10

## Context

The spec left one question open: should translated dashboards default to Perses (an open CNCF standard for dashboards as code) or to Grafana JSON (the larger install base)? Both writers exist and pass their checks: Perses dashboards pass `percli lint`, and Grafana dashboards import into the lab Grafana. Until now `opsmk translate` wrote both formats every time, which doubled the files to review in a migration repo.

## Decision

`opsmk translate` writes Perses dashboards by default. `--dashboards grafana` writes Grafana JSON only, and `--dashboards both` writes both. The Perses rendering names the files in both formats, so the names match.

## Consequences

- A migration repo holds one dashboard format unless it asks for two. `opsmk check` validates whichever of `perses/` and `grafana/` is present.
- Re-running translate with a different format removes the files of the format no longer written, as it removes any other stale output it generated.
- Grafana users add `--dashboards grafana`. Perses can also import Grafana JSON, so a team can change its mind later without re-extracting.
