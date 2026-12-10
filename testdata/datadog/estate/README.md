# Prototype estate (synthetic)

A small, hand-designed Datadog estate modelled on the OpenTelemetry demo app (Astronomy Shop): 5 dashboards, 22 monitors and 3 SLOs, plus monitor events (`history.json`) and a usage export (`usage.csv`). Every name and value is invented; URLs and addresses use `example.com`.

It complements the generated corpus in `../monitors.json`:

| | Generated corpus | This estate |
| --- | --- | --- |
| Size | 240 monitors | 30 assets |
| Monitors | Common metric shapes, varied | One of every monitor type, including composite, RUM, audit, event, synthetics, trace analytics and SLO alerts |
| Dashboards | none | Full widget definitions as `GET /api/v1/dashboard/{id}` returns them: classic `q` requests, formula queries, groups, logs and spans queries, and widgets with no query (note, iframe, image) |
| SLOs | none | Metric and monitor-based SLOs |

Each file is in the shape the Datadog API returns for one object: `monitors/<id>.json` like `GET /api/v1/monitor/{id}`, `dashboards/<id>.json` like `GET /api/v1/dashboard/{id}`, `slos/<id>.json` like one item of `GET /api/v1/slo`.

## Provenance

Copied on 2026-12-09 from the earlier prototype repository `opsmastery/omk`, folder `testdata/estate` (and `testdata/estate-usage.csv`, renamed `usage.csv`), at commit `9990a7634d081bece95b1d27f66759545535b21b`. Same owner, Apache-2.0. `generate.py` is the prototype's generator, kept for reference; the JSON files here are the source of truth and are not regenerated. `manifest.json` still names the prototype's tool (`omk_version`).

Uses in this repository:

- `internal/source/datadog`: the monitors and SLOs are read through the reader in a test.
- `lab/ddseed`: the seeder creates these assets first, then generated ones up to the requested count.
- Dashboards are read for widget queries once the M2 dashboard reader fetches each dashboard.
