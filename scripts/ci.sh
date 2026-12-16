#!/usr/bin/env bash
# Local CI for this repo. Runs on this machine, not on a GitHub runner.
# Run it with `make ci` or scripts/ci.sh; the pre-push hook (if enabled) runs it too.
set -euo pipefail
cd "$(dirname "$0")/.."
TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT
step() { printf '\n== %s\n' "$*"; }
need() { command -v "$1" >/dev/null 2>&1 || { echo "missing tool: $1 ($2)" >&2; exit 1; }; }

need go "https://go.dev/dl"
need golangci-lint "brew install golangci-lint (CI pinned v2.15.0)"

step "make ci"; make ci

step "promtool check and test"
PROMTOOL="$(scripts/install-promtool.sh)" make promtool-check
PROMTOOL="$(scripts/install-promtool.sh)" make promtool-test

step "OpenSLO validate"
OSLO="$(scripts/install-oslo.sh)" make slo-check

step "govulncheck"
need govulncheck "go install golang.org/x/vuln/cmd/govulncheck@latest"
govulncheck ./...

step "gitleaks (full history)"
need gitleaks "brew install gitleaks"
gitleaks git . --redact --verbose --exit-code 1

step "opsmk check on translated output (what the GitHub Action runs)"
SOURCE_DATE_EPOCH=0 go run ./cmd/opsmk translate -i testdata/datadog/snapshot.json -o "$TMP/action-out"
go run ./cmd/opsmk check "$TMP/action-out"

printf "\nlocal CI passed\n"
