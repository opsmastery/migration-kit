# Dynatrace fixtures

Scrubbed responses from a Dynatrace SaaS trial tenant, used to test the Dynatrace reader offline. No test here needs a tenant or credentials.

The files in `platform/` are copies of Telemetry Value Tracker's fixtures for the same endpoints ([tvt `testdata/dynatrace`](https://github.com/opsmastery/tvt/tree/main/testdata/dynatrace), captured 2026-12-19, at tvt commit `6328d2e`). tvt's scrubber replaced the environment ID, account, user IDs and tokens with stable fake values before they were committed there. Its [ADR 0015](https://github.com/opsmastery/tvt/blob/main/docs/adr/0015-dynatrace-on-a-platform-only-tenant.md) says what each file shows.

| File | Request |
|---|---|
| `platform/settings_builtin_davis_anomaly-detectors.json` | `GET /platform/classic/environment-api/v2/settings/objects?schemaIds=builtin:davis.anomaly-detectors` |
| `platform/slos.json` | `GET /platform/slo/v1/slos` |
| `platform/documents.json` | `GET /platform/document/v1/documents` (the two seeded documents and four of the tenant's 436 ready-made ones) |
| `platform/document_1_content.json` | `GET /platform/document/v1/documents/00000000-0000-4000-8000-000000000002/content` (the seeded dashboard) |
| `platform/document_2_content.json` | `GET /platform/document/v1/documents/00000000-0000-4000-8000-000000000003/content` (the seeded notebook) |
| `platform/query_timeseries_requests.json` | `POST /platform/storage/query/v1/query:execute` with `timeseries sum(tvt.seed.checkout.requests), by: {region}` |
| `platform/query_timeseries_cart_value.json` | The same, with `timeseries avg(tvt.seed.checkout.cart_value), by: {region}` |
| `platform/query_timeseries_errors.json` | The same, with `timeseries sum(tvt.seed.checkout.errors), by: {region}` |
| `platform/query_davis_events_detector.json` | The same path, with ``fetch dt.davis.events, from:"2026-12-24T21:00:00Z", to:"2026-12-24T22:00:00Z" \| filter dt.settings.schema_id == "builtin:davis.anomaly-detectors" \| sort timestamp asc \| limit 50`` |
| `platform/query_timeseries_errors_firing.json` | The same path, with `timeseries sum(tvt.seed.checkout.errors), by: {region}` over the same hour at one minute |

`query_davis_events_detector.json` is the seeded detector's firing history, captured by opsmk on 2026-12-24: one Davis event, closed. A query on events is billed by the bytes it scans. This one scanned 36,201 bytes and was sent once, with approval. Do not send it again to refresh the file. The `queryId`, the `event.id` and the two correlation values were replaced; the settings object id is the one in `snapshot.json`, which is how the event is matched to the detector. `query_timeseries_errors_firing.json` is the series that made it fire (0 bytes scanned).

The three other `query_timeseries_*` files (requests, cart value, errors) were captured by opsmk on 2026-12-24, not copied from tvt. They are the seeded dashboard's and detector's queries over a fixed window, `from:"2026-12-19T22:00:00Z", to:"2026-12-19T23:30:00Z", interval:1m`, the 90 minutes that hold the seeded data. Each scanned 0 bytes (`scannedBytes` in the file). Only the `queryId` was replaced: the responses hold no environment ID, account or user. `TestDecodeGrailTimeseriesFixtures` in `internal/parity/backend` pins how they read. They are for the Dynatrace side of panel parity, which is not built.

`snapshot.json` is the snapshot the reader builds from them, with a fixed extraction time. `go test ./internal/source/dynatrace -run TestExtractFixtures -update` rewrites it.

## Before adding a fixture

`TestFixturesAreScrubbed` in `internal/source/dynatrace` fails if a file here holds a Dynatrace token, a JWT, an email outside `example.com` or an environment ID other than `abc12345`. Run it before every commit that adds a fixture, and read the file yourself: a name inside free text, such as a dashboard title, is not something a pattern can find. Never copy a raw capture or a token into this folder.
