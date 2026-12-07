# Contributing

Thanks for helping. A migration tool is only useful if people can trust its output, so most
of this page is about the rules that keep it trustworthy.

## Set up

```bash
go mod tidy
make ci
```

Go 1.24 or later. CI runs vet, tests (Linux and macOS), lint and two guards.

## The rules that matter

1. **Never translate silently.** Every translated asset carries a fidelity grade. Anything
   other than `exact` carries a note saying what changed. `ir.Asset.ValidateGraded` enforces it.
2. **Never claim `exact` without evidence.** An `exact` grade needs a conformance case in
   `conformance/` that passes.
3. **Extraction is read-only.** A source reader never writes to a vendor.
4. **Synthetic test data only.** Nothing in `testdata/` or `conformance/` comes from a real
   estate. Anonymize or invent.
5. **No secrets in artifacts.** Snapshots, reports and logs never contain credentials.
6. **Humans decide cutover.** No command switches a vendor off.
7. **No business content.** Pricing, prospects and partner terms don't belong in this
   repository. `scripts/no-business-guard.sh` fails the build if they appear.
8. **`docs/SPEC.md` is generated.** Change the Spec at its source and run
   `scripts/sync-spec.sh`. A hand edit fails `scripts/check-spec-hash.sh`.

## Making a change

- Branch from `main`; one change per pull request.
- Add tests with the change. Prefer small table-driven unit tests.
- A new function mapping needs a conformance case: the vendor query, the expected output,
  the fixture series, the expected result, and the grade.
- A new source reader or target writer needs a short entry in `docs/ARCHITECTURE.md` and,
  if it changes a decision, an ADR in `docs/adr/`.
- Run `make ci` before opening the pull request.

## Using AI assistance

Fine, with rules. Read [docs/AI-DEVELOPMENT.md](docs/AI-DEVELOPMENT.md): generated code
passes the same deterministic checks as any other, and you are responsible for what you submit.

## Licensing

By contributing you agree your work is licensed under Apache-2.0.
