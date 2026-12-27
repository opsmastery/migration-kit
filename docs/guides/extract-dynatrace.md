# Extract from Dynatrace

`opsmk extract --source dynatrace` reads Davis anomaly detectors, SLOs, Dashboards and Notebooks through the Dynatrace platform APIs. It only reads: every request is a GET.

What it knows comes from recorded answers, not from the docs alone. Each response shape was captured from a Dynatrace SaaS trial tenant with a platform token on 2026-12-19 (Telemetry Value Tracker's [ADR 0015](https://github.com/opsmastery/tvt/blob/main/docs/adr/0015-dynatrace-on-a-platform-only-tenant.md)). The scrubbed captures are the fixtures in `testdata/dynatrace`.

## Credentials

Credentials come from the environment, never from flags:

| Variable | What |
|---|---|
| `DT_ENVIRONMENT` | The environment ID, the `abc12345` in `abc12345.apps.dynatrace.com`. The ID only |
| `DT_PLATFORM_TOKEN` | A platform token with read scopes: `settings:objects:read` and `settings:schemas:read` (anomaly detectors), `slo:slos:read` (SLOs) and the Document service's read scope (Dashboards and Notebooks) |

The first three scope names are the ones the tenant asked for. The document scope was not recorded by name: a request the token may not make fails with Dynatrace's own message, which names the scope it lacks.

Use a token made for the migration, with only these scopes, and revoke it when the migration is done. opsmk never follows a redirect and cuts the token out of every error message.

## What it reads

| Asset | Endpoint | Becomes |
|---|---|---|
| Davis anomaly detector | `/platform/classic/environment-api/v2/settings/objects`, schema `builtin:davis.anomaly-detectors` | A monitor. The DQL is the analyzer input named `query` |
| SLO | `/platform/slo/v1/slos` | An SLO. The DQL is `customSli.indicator` |
| Dashboard | `/platform/document/v1/documents`, then `/{id}/content` | A dashboard, one panel per tile |
| Notebook | the same | A dashboard whose panels are the sections, with an id that starts `dynatrace-notebook-` |

```bash
export DT_ENVIRONMENT=abc12345 DT_PLATFORM_TOKEN=...
opsmk extract --source dynatrace -o snapshot.json
```

```
Extracted 4 assets from Dynatrace to snapshot.json
Left out 155 ready-made documents: a Dynatrace app shipped them, they are not the tenant's own.
Left out 281 documents that are neither a Dashboard nor a Notebook.
Not read: classic dashboards, metric events and classic SLOs. opsmk reads the platform APIs only.
```

The snapshot holds the full definition of every asset. Treat it like the tenant, as the [Datadog guide](extract-datadog.md) says of its snapshot: it is written owner-only and must not go into a shared repository.

## What it leaves out, and what it does not know

- **Ready-made documents.** A tenant ships with hundreds of documents that belong to Dynatrace apps. The trial held 436 documents besides the two seeded ones: 155 ready-made Dashboards and Notebooks, each with an `originAppId`, and 281 documents of other types. Both groups are counted in the summary and not extracted.
- **Documents private to someone else.** The list holds only what the token's user can see. A private document of another user is not in it, and opsmk cannot know it exists.
- **The classic tier.** The trial tenant has no classic dashboards API (404), no objects in the metric events schema and no classic token. Classic dashboards, metric events, classic SLOs and Managed clusters are not read, and the summary says so on every run.
- **Shapes not seen on a tenant.** Only `data` tiles with the `lineChart` visualization and `dql` notebook sections were recorded. Any other tile, section or visualization is kept as an unsupported panel with a note that names it. A dashboard's variables are counted in a note and not read. An SLO without `customSli.indicator` is kept with a note.
- **Paging.** Only the first page of each list was seen. Later pages follow the public API reference. A list that ends with fewer items than its `totalCount` fails the run.
- **Links.** Assets carry no link back to the Dynatrace UI: no link shape was recorded.

A request that fails, or a document in the list whose content cannot be read, fails the whole run. No partial snapshot is written.

## Every asset is manual, for now

opsmk does not read or translate DQL yet. Every Dynatrace asset is graded manual with the note `DQL_NOT_TRANSLATED`, and `opsmk translate` stops on a Dynatrace snapshot. `opsmk assess` sizes it from those grades ([assess](../commands/assess.md#dynatrace)), and `opsmk parity panels` says which panel queries parity can never compare ([parity](../commands/parity.md#dynatrace)). What the snapshot is good for today:

- An inventory of the tenant's own detectors, SLOs, Dashboards and Notebooks, with their queries.
- What each query reads. Every query carries `reads`: the metric keys, the dimensions it splits by and filters on, and the tables (`logs`, `spans` and so on), plus its signal when it reads exactly one. This is the reading Telemetry Value Tracker's DQL extractor gives, so `tvt` and `opsmk` agree on what a query touches. It is a list of names, not the query's meaning. A query the extractor does not fully understand is marked `assumed` and the asset gets the note `QUERY_READ_ASSUMED`: the names listed are then a lower bound.
- `opsmk prune`, with the usage CSV that `tvt usage --source dynatrace` writes. That file has rows for Dashboards the query log shows opened. A Dashboard's id here is the id in that file. Detectors, SLOs and Notebooks get no row, so they are never proposed for retirement.

## Try it without a tenant

`lab/mockdt` serves the recorded answers on loopback. See [lab/README.md](../../lab/README.md).

## Limits

Each response is capped at 64 MiB and each listing at 10,000 pages of 500. A 429 is retried after the `Retry-After` it gives, up to five times.
