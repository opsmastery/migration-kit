# Command reference

One page per command. Run `opsmk <command> --help` for the same flags from the binary.

| Command | Does | Reads | Writes |
|---|---|---|---|
| [extract](extract.md) | Snapshot a vendor estate | The vendor's read APIs | `snapshot.json` |
| [assess](assess.md) | Size the migration and estimate effort | A snapshot, optional usage CSV | Standard output only |
| [prune](prune.md) | Mark unused assets for retirement | A snapshot and a usage CSV | A marked snapshot |
| [translate](translate.md) | Translate and grade every asset | A snapshot | Rules, dashboards, SLOs, reports |
| [collector-config](collector-config.md) | Dual-write Collector config | Optional snapshot | Collector YAML |
| [parity](parity.md) | Check old and new behave the same | Rules or snapshot, both backends | JSON and HTML results |
| [check](check.md) | Offline CI check of a migration repo | Files only | Standard output only |

Not built yet: `opsmk parity slo`, `opsmk mcp` and `opsmk serve`. They exist so the command names are reserved, are hidden from `--help`, and exit with "not implemented yet".

`opsmk --version` prints the version. `opsmk completion` writes a shell completion script. Exit codes are in the [reference](../reference.md#exit-codes).

A walk through the whole migration, in order, is in the [guides](../guides/README.md).
