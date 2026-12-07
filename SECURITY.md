# Security policy

## Reporting a vulnerability

Please don't open a public issue. Report it privately through GitHub: the repository's
**Security** tab, then **Report a vulnerability**, or email security@opsmastery.dev. You'll
get an acknowledgement within three working days and a first assessment within ten.

Include the version (`opsmk --version`), the command you ran and what you saw. Leave API
keys, real telemetry and real vendor exports out of the report; a synthetic reproduction is
enough.

## Supported versions

Only the latest release, pre-releases included, gets fixes until `v1.0.0`.

## What opsmk touches

`opsmk` is built so that running it can't change anything in a vendor account or a
monitoring backend:

- **Extraction is read-only.** It uses read-scoped keys and documented APIs. It never
  creates, edits, mutes or deletes anything at a source.
- **Credentials stay local.** Keys are read from the environment or a local secret store,
  never written into snapshots, reports or logs.
- **Output is files.** Translated assets are written as files for review. Deploying them is
  the customer's pipeline.
- **No cutover.** The tool never switches a vendor off.

A way to make `opsmk` write to a source, leak a credential into an artifact, or execute
content from a vendor export counts as a security problem.
