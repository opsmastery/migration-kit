# Extract from Datadog

`opsmk extract` reads monitors, dashboards and SLOs through Datadog's documented APIs. It only reads.

## Keys

Credentials come from the environment, never from flags:

| Variable | What |
|---|---|
| `DATADOG_API_KEY` | An API key |
| `DATADOG_APP_KEY` | An application key scoped to `monitors_read`, `dashboards_read` and `slos_read`; add `events_read` for `opsmk parity alerts` and `timeseries_query` for `opsmk parity panels` |
| `DD_SITE` (or `DATADOG_SITE`) | The site, when it is not `datadoghq.com`: for example `datadoghq.eu`, `us5.datadoghq.com` or `ddog-gov.com` |

`DD_SITE` must be a Datadog domain: opsmk refuses anything else, and never follows a redirect, so the keys only ever go to Datadog.

Use a key made for the migration, with only these scopes, and revoke it when the migration is done.

## The snapshot

```bash
opsmk extract -o snapshot.json
```

The snapshot holds the full configuration of every monitor, dashboard and SLO, including notification text, so treat it like the account itself:

- It is written owner-only (mode 0600), through a temporary file, so a failed run never leaves a partial snapshot.
- `-o -` writes it to standard output (the summary line then goes to standard error), for piping into another tool. The shell decides the permissions of a file you redirect to.
- An output that already exists must be a regular file: opsmk refuses a symlink, named pipe or device, and checks that it can write in the folder before calling Datadog.
- Do not commit the snapshot to a shared repository. The translated output is what goes into the migration repo.

## Limits

Each response is capped at 256 MiB and each listing at 10,000 pages. A large account takes one request per page of 100 monitors, dashboards or SLOs, and waits out Datadog's rate limits (a 429 is retried after the reset time it gives).
