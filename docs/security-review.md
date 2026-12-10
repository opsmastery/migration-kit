# Security review (2026-12-10)

Scope, as the RC checklist sets it: the Datadog reader, the CLI's file handling, and the escaping of asset text in every output. The threat model is untrusted asset text (titles, queries, messages written by anyone with Datadog access), an untrusted snapshot or report file (for example from a pull request), and the environment the user runs opsmk in.

## Findings and fixes

| # | Area | Finding | Severity | Fix |
|---|---|---|---|---|
| 1 | Reader, parity clients | A redirect to another host would carry `DD-API-KEY` and `DD-APPLICATION-KEY`: Go strips only `Authorization`, `Cookie` and the like, not custom headers. | Medium | Datadog clients follow no redirects (`datadog.NoRedirect`); the Prometheus client follows same-host redirects only, as its headers may carry credentials. |
| 2 | Reader | `DD_SITE` accepted any host name, so a typo or a planted value sent the keys to that host. | Medium | A site must be `datadoghq.com`, `datadoghq.eu` or `ddog-gov.com`, or a subdomain of one, in lower case. |
| 3 | Markdown report | An asset title with `@user` or `@org/team` notified them when the summary was posted to a pull request, and `[text](url)` formed a link. The vendor and target in the heading were not escaped. | Medium | `@` is followed by a zero-width space, brackets are escaped, and the heading goes through the same escaping as table cells. |
| 4 | `opsmk extract` | The snapshot, the full configuration of the account's monitors including notification text, was written world-readable, and a failed write left a partial file. | Low | Written 0600 through a temporary file in the same folder, renamed into place. |
| 5 | `opsmk check` | Paths the report lists for dashboards and SLOs were opened without confinement, so a report from a pull request could probe for files outside the repository. | Low | A listed path must be local (`filepath.IsLocal`); otherwise it is an error and is never opened. |
| 6 | Reader | Responses were read without a size limit, and a server that never sent a short page made listing endless. | Low | 256 MiB per response; at most 10,000 pages per listing. |

Fixed earlier in this release (#26): `opsmk translate` removes stale files only through `os.Root`, never through a symlink, and writes nothing through a symlink.

## Checked, no change needed

- **HTML report:** `html/template` escapes every field by context; a `javascript:` origin URL is neutralised in `href`; the page loads nothing external. Tests cover both.
- **Prometheus rules:** the only asset text in a rule is the `summary` annotation, whose Go template delimiters are escaped. Labels and the rule file are written by the YAML encoder.
- **Dashboards:** Perses and Grafana files are written by the JSON encoder.
- **Collector configuration:** credentials are `${env:…}` references, never values.
- **Secrets:** keys are read from the environment and sent only as request headers; error messages carry the API path and a truncated response body, never a key.
- **YAML input** (mapping packs, OpenSLO and rule files in `check`): `gopkg.in/yaml.v3` v3.0.1, which limits alias expansion.
- **GitHub Action:** prints raw output with workflow commands disabled and escapes annotation text (fixed before this review).
- **MCP server:** not implemented yet; review it when it is.

## Out of scope

Supply chain and release signing (cosign, SBOM) belong to the first release run, a separate RC item.
