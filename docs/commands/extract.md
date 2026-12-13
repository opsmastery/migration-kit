# opsmk extract

Reads dashboards, monitors and SLOs from a vendor's documented APIs into a local snapshot. Read-only: it never changes the vendor account.

```bash
export DATADOG_API_KEY=... DATADOG_APP_KEY=...   # DD_SITE for sites other than datadoghq.com
opsmk extract -o snapshot.json
```

| Flag | Default | Meaning |
|---|---|---|
| `-o, --output` | `snapshot.json` | File to write, owner-only. `-` writes to standard output. |
| `--source` | `datadog` | Source system. Datadog is the only one today. |
| `--api-url` | the site's | API base URL to use instead of the site's, for a proxy in front of Datadog. https only, no user information or query. |
| `--ca-file` | none | PEM file of extra CA certificates to trust, for a proxy that inspects TLS. The system roots stay trusted. |

Credentials come from the environment and never from flags. The application key needs `monitors_read`, `dashboards_read` and `slos_read`. `DD_SITE` must be a Datadog domain, and redirects are never followed, so the keys only go to Datadog, or to the `--api-url` you name.

The snapshot holds full configuration, including notification text. Treat it like the account. Do not commit it to a shared repository.

Exit code 1 when a request fails or the output cannot be written. A failed run never leaves a partial snapshot. See the [Datadog guide](../guides/extract-datadog.md) for scopes and sites.
