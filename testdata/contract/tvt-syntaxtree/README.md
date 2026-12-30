# tvt syntax tree contract copy

opsmk reads Dynatrace queries with the parsers of Telemetry Value Tracker (tvt): `dql.ParseTree` for DQL and `dtselector.ParseTree` for metric selectors. Each returns the query as a syntax tree. The form of the trees is named `tvt.syntaxtree/v1` and is described in tvt's `docs/syntax-tree.md`.

The file here is a copy of the golden file tvt tests its parsers against, in tvt's `pkg/parse/syntaxtree/testdata/`.

| File | What it is |
|---|---|
| `golden.json` | A corpus of DQL queries and metric selectors, each with the tree the parser returns, or its error |
| `source.json` | Written by the copy script: the tvt commit or module version, and the SHA-256 of the copy |

## What reads it

`internal/lang/contract_test.go`:

- The copy matches `source.json`, so it was not edited after it was copied.
- The copy was taken from the tvt version `go.mod` names.
- The parsers of that version give, for every input in the copy, exactly the tree or the error the copy holds.
- Every node kind and every field in the copy is one opsmk lists, and every kind opsmk lists is in the copy.

The last check is the reader's side of the contract. tvt may add a node kind or an optional field without a new format name, and a reader must refuse a kind it does not know. A refreshed copy with a new kind fails the test until the translation handles the kind or refuses it on purpose.

Nothing in opsmk translates from the trees yet. The test holds the form still while that is built.

## Refreshing

Never edit the copy. When `go.mod` moves to another tvt version, or the file changes in tvt:

```bash
scripts/sync-tvt-contract.sh v0.2.0-rc3    # the tvt module version in go.mod
scripts/sync-tvt-contract.sh ../tvt        # or a tvt checkout, at its committed HEAD
go test ./internal/prune/ ./internal/cli/ ./internal/lang/
```

A failing test after a refresh means tvt changed what it writes: teach the reader the change or stop the tvt change, in the same pass. The script does not touch `go.mod` or `go.sum`. It refreshes the usage CSV copies in `../tvt-usage/` in the same run.
