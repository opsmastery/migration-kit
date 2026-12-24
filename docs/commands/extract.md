# opsmk extract

Reads dashboards, monitors and SLOs from a vendor's documented APIs into a local snapshot. Read-only: it never changes the vendor account.

```bash
export DATADOG_API_KEY=... DATADOG_APP_KEY=...   # DD_SITE for sites other than datadoghq.com
opsmk extract -o snapshot.json

export DT_ENVIRONMENT=abc12345 DT_PLATFORM_TOKEN=...
opsmk extract --source dynatrace -o snapshot.json
```

| Flag | Default | Meaning |
|---|---|---|
| `-o, --output` | `snapshot.json` | File to write, owner-only. `-` writes to standard output. |
| `--source` | `datadog` | Source system: `datadog` or `dynatrace`. |
| `--api-url` | the vendor's | API base URL to use instead of the vendor's own, for a proxy in front of it. https only, no user information or query. |
| `--ca-file` | none | PEM file of extra CA certificates to trust, for a proxy that inspects TLS. The system roots stay trusted. |

Credentials come from the environment and never from flags. The application key needs `monitors_read`, `dashboards_read` and `slos_read`. `DD_SITE` must be a Datadog domain, and redirects are never followed, so the keys only go to Datadog, or to the `--api-url` you name.

The snapshot holds full configuration, including notification text. Treat it like the account. Do not commit it to a shared repository.

## Dynatrace

`--source dynatrace` reads Davis anomaly detectors, SLOs, and the tenant's own Dashboards and Notebooks through the platform APIs, with a platform token. `DT_ENVIRONMENT` is the environment ID only (the `abc12345` in `abc12345.apps.dynatrace.com`): a URL or a host name is refused, so the token only goes to that environment, or to the `--api-url` you name.

- A document a Dynatrace app shipped (one with an `originAppId`) is counted in the summary and left out. It is not the tenant's own. The count is also written into the snapshot (`leftOut`), where `opsmk assess` reads it.
- A Notebook is read as a dashboard whose panels are its sections. Its id starts with `dynatrace-notebook-`.
- Every asset is graded manual with the note `DQL_NOT_TRANSLATED`. opsmk does not translate DQL yet, and `opsmk translate` refuses a Dynatrace snapshot. Today the snapshot is an inventory, the input `opsmk assess` sizes, and the input `opsmk prune` matches Dynatrace usage rows against.
- Classic dashboards, metric events and classic SLOs are not read. See the [Dynatrace guide](../guides/extract-dynatrace.md) and the [limitations](../limitations.md).

Exit code 1 when a request fails or the output cannot be written. A failed run never leaves a partial snapshot. See the [Datadog guide](../guides/extract-datadog.md) for scopes and sites.
