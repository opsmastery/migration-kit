#!/usr/bin/env bash
# Copies the usage CSV contract files from tvt into testdata/contract/tvt-usage
# and records where they came from: the tvt commit (or module version) and the
# SHA-256 of each file. internal/prune's contract test reads that record and
# fails when a copy no longer matches it, so the copies are never edited by hand.
#
#   scripts/sync-tvt-contract.sh ../tvt      a tvt checkout: copies what is committed at its HEAD
#   scripts/sync-tvt-contract.sh v0.2.0      a tvt module version, fetched with go mod download
#
# It never touches go.mod or go.sum.
set -euo pipefail
cd "$(dirname "$0")/.."

MODULE="github.com/opsmastery/tvt"
SRC_PATH="testdata/contract/usage"
DEST="testdata/contract/tvt-usage"
FILES="datadog.csv dynatrace.csv"

[ $# -eq 1 ] || { echo "usage: $0 <tvt checkout | tvt module version>" >&2; exit 2; }
src="$1"

sha() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | cut -d' ' -f1
  else shasum -a 256 "$1" | cut -d' ' -f1; fi
}

TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT
commit=""; version=""

if [ -d "$src" ]; then
  git -C "$src" rev-parse --is-inside-work-tree >/dev/null 2>&1 || { echo "$src is not a git checkout" >&2; exit 1; }
  grep -q "^module $MODULE\$" "$src/go.mod" 2>/dev/null || { echo "$src is not a checkout of $MODULE" >&2; exit 1; }
  # Only what is committed counts: the record names a commit, so the copy must be that commit's file.
  if [ -n "$(git -C "$src" status --porcelain -- "$SRC_PATH")" ]; then
    echo "$src has uncommitted changes under $SRC_PATH: commit them first" >&2; exit 1
  fi
  commit="$(git -C "$src" rev-parse HEAD)"
  for f in $FILES; do
    git -C "$src" show "HEAD:$SRC_PATH/$f" > "$TMP/$f" || { echo "tvt $commit has no $SRC_PATH/$f" >&2; exit 1; }
  done
else
  version="$src"
  command -v go >/dev/null 2>&1 || { echo "missing tool: go" >&2; exit 1; }
  # Run outside this module, so go.mod and go.sum here are never read or written.
  info="$(cd "$TMP" && go mod download -json "$MODULE@$version")" || { echo "cannot download $MODULE@$version" >&2; exit 1; }
  dir="$(printf '%s\n' "$info" | sed -n 's/^[[:space:]]*"Dir": "\(.*\)",\{0,1\}$/\1/p' | head -1)"
  commit="$(printf '%s\n' "$info" | sed -n 's/^[[:space:]]*"Hash": "\(.*\)",\{0,1\}$/\1/p' | head -1)"
  [ -n "$dir" ] && [ -d "$dir" ] || { echo "go mod download gave no directory for $MODULE@$version" >&2; exit 1; }
  for f in $FILES; do
    [ -f "$dir/$SRC_PATH/$f" ] || { echo "$MODULE@$version has no $SRC_PATH/$f" >&2; exit 1; }
    cp "$dir/$SRC_PATH/$f" "$TMP/$f"
  done
fi

mkdir -p "$DEST"
{
  printf '{\n'
  printf '  "module": "%s",\n' "$MODULE"
  printf '  "path": "%s",\n' "$SRC_PATH"
  printf '  "commit": "%s",\n' "$commit"
  printf '  "version": "%s",\n' "$version"
  printf '  "files": {\n'
  sep=""
  for f in $FILES; do
    printf '%s    "%s": "%s"' "$sep" "$f" "$(sha "$TMP/$f")"
    sep=$',\n'
  done
  printf '\n  }\n}\n'
} > "$TMP/source.json"

for f in $FILES; do cp "$TMP/$f" "$DEST/$f"; chmod 644 "$DEST/$f"; done
cp "$TMP/source.json" "$DEST/source.json"; chmod 644 "$DEST/source.json"

echo "Copied $FILES from $MODULE ${commit:-$version} into $DEST."
echo "Now run: go test ./internal/prune/ ./internal/cli/"
