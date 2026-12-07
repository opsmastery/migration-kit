# AI-assisted development

How to split work between frontier Claude and local models without lowering quality. The principle: **a cheaper model may write the code only where a deterministic check can tell you it is wrong.**

## Routing rule

Ask three questions about a task:

1. Can a test, linter or schema check prove it is right? If no, use Tier A.
2. Does it touch more than one package, or change the IR, grading or parity semantics? If yes, Tier A.
3. Is the spec complete enough that a junior could do it without asking? If no, Tier A or B writes the spec first.

Otherwise it can go down a tier.

## Tiers

### Tier A: frontier Claude
- IR design and changes (`internal/ir`)
- Query-language parsers and writers (Datadog, NRQL, DQL to PromQL and others)
- Parity semantics: what counts as a match, tolerance, unproven
- Temporality and dual-write design, Collector configuration
- Security review, privacy of customer data, release signing
- Architecture decision records
- Debugging failures that survive one Tier B attempt

### Tier B: Sonnet or Haiku, or a large local coder model (30B and up)
- Vendor API readers with recorded fixtures
- Writers for formats with a published schema (Grafana, Perses, OpenSLO)
- Report generation, CLI wiring, config loading
- Refactors inside one package with tests already in place
- Docs and guides drafted from code

### Tier C: small local model (7B to 14B)
- Synthetic fixtures and corpus cases
- Table-driven tests for already-specified mappings
- Boilerplate, doc comments, README sections
- Commit messages, changelog entries, PR descriptions
- Renames and mechanical edits checked by the compiler

## Verifiers (the reason lower tiers are safe)

| Verifier | Command | Catches |
|---|---|---|
| Compile, vet | `make vet` | Wrong types, dead code |
| Unit tests with race detector | `make test` | Logic regressions |
| Conformance corpus | `go test ./conformance/...` | Translation drift |
| Lint | `make lint` | Style, error wrapping |
| Business guard | `make guard` | Business terms in the repo |
| Spec hash | `make spec-check` | Edited generated spec |
| Grade invariant | `ValidateGraded` | Silent non-exact translation |

A Tier B or C change that does not pass all of these is discarded, not repaired by hand.

## Escalation

- Two failed attempts at the same tier: move up one tier, and give the higher tier the failure output.
- Any change that makes a test weaker (deleted case, loosened tolerance) is escalated to Tier A for review.
- A Tier C result is spot-checked: read the diff, run the verifiers, and sample five generated cases against the vendor docs.

## Local model setup (suggested)

Run through any OpenAI-compatible local server (Ollama, LM Studio, llama.cpp). Keep prompts small: one file or one function, the interface it must meet, and the failing test. Give the local model no secrets and no customer data; fixtures must be synthetic.

Before relying on a local model for a task class, run the tier check: give it three past tasks of that class with known-good diffs and see whether the verifiers pass. If it passes three of three, route that class to it.

## Claude Code sessions

`CLAUDE.md` at the repo root (not committed) gives a session the layout, commands and invariants. `SESSION_PROMPT.md` (not committed) holds the opening prompt. Use Tier A sessions for M1 parsers and M3 parity; use shorter, narrower sessions for B work.

## Privacy

Prompts and fixtures must never contain customer telemetry, credentials or estate exports from real engagements. Use the synthetic estate in `testdata/`.
