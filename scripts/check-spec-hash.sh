#!/usr/bin/env bash
# Fails if docs/SPEC.md was edited by hand (its body no longer matches the
# hash recorded by scripts/sync-spec.sh). Optional args: other files to check.
set -euo pipefail
cd "$(dirname "$0")/.."

sha() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum | cut -d' ' -f1; else shasum -a 256 | cut -d' ' -f1; fi
}

rc=0
for f in docs/SPEC.md "$@"; do
  [ -f "$f" ] || { echo "check-spec-hash: $f not found" >&2; rc=1; continue; }
  want=$(head -n1 "$f" | sed -n 's/^<!-- spec-sha256: \([0-9a-f]\{64\}\).*/\1/p')
  [ -n "$want" ] || { echo "check-spec-hash: $f has no spec-sha256 header" >&2; rc=1; continue; }
  got=$(tail -n +3 "$f" | sha)
  if [ "$want" = "$got" ]; then
    echo "check-spec-hash: $f ok"
  else
    echo "check-spec-hash: $f does not match its recorded hash (edited by hand?)" >&2
    rc=1
  fi
done
exit $rc
