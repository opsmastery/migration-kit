#!/usr/bin/env bash
# Writes the public Spec into docs/SPEC.md (and any extra destinations) with a
# header that records the SHA-256 of the body, so CI can detect hand edits.
#
# Usage: scripts/sync-spec.sh <exported-spec.md> [extra-dest.md ...]
#
# The export must come from the "Spec" tab of the Claude doc only, never from
# the "Business" tab. The source of truth is the doc; do not edit SPEC.md by hand.
set -euo pipefail
cd "$(dirname "$0")/.."

SOURCE_NOTE='Claude doc 80cc6bed-a70c-4557-bff5-c13277a62c5a, tab "Spec"'

sha() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum | cut -d' ' -f1; else shasum -a 256 | cut -d' ' -f1; fi
}

[ $# -ge 1 ] || { echo "usage: $0 <exported-spec.md> [extra-dest ...]" >&2; exit 2; }
src=$1; shift
[ -s "$src" ] || { echo "sync-spec: $src is missing or empty" >&2; exit 2; }

h=$(sha < "$src")
for dest in docs/SPEC.md "$@"; do
  mkdir -p "$(dirname "$dest")"
  {
    printf '<!-- spec-sha256: %s | source: %s | synced: %s -->\n\n' "$h" "$SOURCE_NOTE" "$(date -u +%Y-%m-%d)"
    cat "$src"
  } > "$dest"
  echo "wrote $dest (sha256 $h)"
done
