# tvt usage CSV contract copies

`opsmk prune --usage` reads the CSV that `tvt usage` (Telemetry Value Tracker) writes. The files here are copies of the golden files tvt writes with its real command and tests byte for byte, in tvt's `testdata/contract/usage/`.

| File | What it is |
|---|---|
| `datadog.csv` | What `tvt usage` writes for Datadog: monitors, dashboards and SLOs, with every source |
| `dynatrace.csv` | What `tvt usage --source dynatrace` writes: one Dashboard the query log shows opened |
| `source.json` | Written by the copy script: the tvt commit or module version, and the SHA-256 of each copy |

## What reads them

- `internal/prune/contract_test.go`: the copies match `source.json`, the real reader gives exactly the expected rows for each file, and each file is refused for the other vendor's snapshot.
- `internal/cli/prune_test.go` (`TestPruneTVTUsageContract`): the whole `opsmk prune` command on the Dynatrace file and the Dynatrace fixture snapshot.

## Refreshing

Never edit a copy. Change the file in tvt, then:

```bash
scripts/sync-tvt-contract.sh ../tvt        # a tvt checkout, at its committed HEAD
scripts/sync-tvt-contract.sh v0.2.0        # or a tvt module version that holds the files
go test ./internal/prune/ ./internal/cli/ ./internal/lang/
```

A failing reader test after a refresh means tvt changed the format: fix the reader or stop the tvt change, in the same pass. The script does not touch `go.mod` or `go.sum`. It refreshes the syntax tree copy in `../tvt-syntaxtree/` in the same run.
