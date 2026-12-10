# ddseed: seed a lab Datadog account

`ddseed` fills a **lab** Datadog account with synthetic monitors, dashboards and SLOs, so `opsmk` can be tested against the real API at a realistic size. It is a separate tool from `opsmk` on purpose: `opsmk` only reads from vendors, `ddseed` writes.

Use it only on an account you own for testing. Never point it at a production or customer account.

## What it creates

`--count N` assets in all:

1. The prototype estate in `testdata/datadog/estate` (29 of its 30 assets; the Synthetics monitor is skipped because its test does not exist in your account). References between estate assets (composite monitors, SLO alerts, monitor-based SLOs, dashboard widgets that point at monitors and SLOs) are rewritten to the new IDs.
2. Generated assets from `internal/synth` up to `N`, split by `--mix` (default `70,20,10`: monitors, dashboards, SLOs).

Pass `--estate ""` to skip the estate. The same `N` always plans the same assets, and a larger `N` plans a superset, so you can grow a seeded account in steps.

## Safety

- **Nobody is notified.** Every monitor's message is replaced with a fixed sentence with no `@` handles, and escalation messages are dropped. Monitors on metrics your account receives (such as `system.cpu.user`) can still change state; they just alert no one.
- **Marked.** Monitors and SLOs get the tags `opsmk-seed:v1` and `opsmk-seed-key:<key>`; dashboards get `opsmk-seed:v1 key=<key>` at the end of their description. `destroy` deletes only assets with the marker.
- **Explicit writes.** `apply` and `destroy` do nothing without `--yes`. `--count` is capped at 2000.
- **Idempotent.** `apply` lists what is already seeded and creates only what is missing. A refused asset is reported and the run continues; assets that depend on it are skipped.
- **Its own key.** It reads `DATADOG_SEED_APP_KEY` and never `DATADOG_APP_KEY`, so `opsmk`'s read-only key cannot be used to write.

## Credentials

Create a separate application key with these scopes: `monitors_read`, `monitors_write`, `dashboards_read`, `dashboards_write`, `slos_read`, `slos_write`. Store it in the macOS Keychain:

```bash
security add-generic-password -a "$USER" -s opsmk-datadog-seed-app-key -w
```

## Run

From the repository root:

```bash
go run ./lab/ddseed plan --count 150 --out /tmp/ddseed-plan.json     # offline; read the plan first

export DATADOG_API_KEY="$(security find-generic-password -s opsmk-datadog-api-key -w)"
export DATADOG_SEED_APP_KEY="$(security find-generic-password -s opsmk-datadog-seed-app-key -w)"
go run ./lab/ddseed apply --count 150 --yes
go run ./lab/ddseed status
go run ./lab/ddseed destroy --yes        # removes every seeded asset, and nothing else
```

Set `DD_SITE` for sites other than datadoghq.com.

## Expect

- Some estate monitors use features your account may not have (RUM, audit trail, event monitors). Datadog refuses those; `apply` lists them as failed and carries on.
- Seeded dashboards read back as manual with `NO_QUERY` until the M2 dashboard reader fetches each dashboard's widgets.
