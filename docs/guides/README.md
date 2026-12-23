# Guides

Start with [Getting started](getting-started.md), then follow a migration in order:

1. [Extract from Datadog](extract-datadog.md): keys, scopes, sites and the snapshot.
   [Extract from Dynatrace](extract-dynatrace.md): the platform token, what is read and what is left out. Extract only for now.
2. [Prune what nobody uses](prune.md): usage evidence from TVT or an export, and the idle period.
3. [Read the fidelity report](fidelity-report.md): grades, notes, mapping packs and what needs a person.
4. [Run a dual-write window and prove parity](dual-write-and-parity.md): the Collector config, then ingest, alert and panel parity.
5. [Review a migration pull request](migration-pr.md): the repo layout, `opsmk check` and the GitHub Action.

For maintainers: [Releasing](releasing.md).
