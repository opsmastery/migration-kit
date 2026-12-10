# Review a migration pull request

The migration lands as a Git pull request. People review it, and people choose the cutover date.

## The repo

Commit the folder `opsmk translate` writes, plus the parity results:

```
migration/
  .opsmk-generated.json
  prometheus/   rules
  perses/       dashboards (and grafana/ when requested)
  openslo/      SLOs
  report/       fidelity.json, fidelity.html, fidelity.md
  parity/       opsmk parity ... --json results and promtool tests
```

Paste `report/fidelity.md` into the pull request description. It lists every asset that is not exact, with its note, and neutralises `@` mentions and links in asset titles, so posting it pings no one.

## opsmk check

```bash
opsmk check migration --require-parity --min-auto 0.8
```

It reads files only, with no network or credentials, and fails when:

- the report does not parse, a non-exact asset has no note, or the totals do not add up;
- a rule file does not parse, an alert's grade does not match the report, or a translated monitor has no rule;
- a dashboard or SLO file the report lists is missing, is not a valid file of its kind, or lies outside the repository;
- a parity result failed, or alert and panel results exist without an ingest pass.

`--require-parity` makes every translated alert need parity evidence (a result, or a promtool test when unproven). `--min-auto` and `--max-manual` set the bar for the estate.

## In CI

[examples/github-actions/migration-check.yml](../../examples/github-actions/migration-check.yml) runs `opsmk check` through the action in this repository, then `promtool check rules` and the generated tests. Pin the action to a release tag.

## What reviewers look at

1. Every manual asset has an owner who will rebuild it.
2. Every approximate note is understood, and its parity result passed.
3. Retired assets were signed off by the people who own them.
4. Unproven alerts have a promtool test that matches what the alert is for.
