#!/usr/bin/env bash
# Copies the contract files from tvt into testdata/contract and records where
# they came from: the tvt commit (or module version) and the SHA-256 of each
# file. The contract tests read that record and fail when a copy no longer
# matches it, so the copies are never edited by hand. Two sets are copied:
#
#   testdata/contract/tvt-usage       the usage CSV golden files (internal/prune reads them)
#   testdata/contract/tvt-syntaxtree  the syntax tree golden file (internal/lang reads it)
#
#   scripts/sync-tvt-contract.sh ../tvt      a tvt checkout: copies what is committed at its HEAD
#   scripts/sync-tvt-contract.sh v0.2.0      a tvt module version, fetched with go mod download
#
# It never touches go.mod or go.sum.
set -euo pipefail
cd "$(dirname "$0")/.."

MODULE="github.com/opsmastery/tvt"
# One line per set: the path in tvt, the folder here, then the files.
SETS="testdata/contract/usage testdata/contract/tvt-usage datadog.csv dynatrace.csv
pkg/parse/syntaxtree/testdata testdata/contract/tvt-syntaxtree golden.json"

[ $# -eq 1 ] || { echo "usage: $0 <tvt checkout | tvt module version>" >&2; exit 2; }
src="$1"

sha() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1" | cut -d' ' -f1
  else shasum -a 256 "$1" | cut -d' ' -f1; fi
}

TMP="$(mktemp -d)"; trap 'rm -rf "$TMP"' EXIT
commit=""; version=""; dir=""

if [ -d "$src" ]; then
  git -C "$src" rev-parse --is-inside-work-tree >/dev/null 2>&1 || { echo "$src is not a git checkout" >&2; exit 1; }
  grep -q "^module $MODULE\$" "$src/go.mod" 2>/dev/null || { echo "$src is not a checkout of $MODULE" >&2; exit 1; }
  commit="$(git -C "$src" rev-parse HEAD)"
else
  version="$src"
  command -v go >/dev/null 2>&1 || { echo "missing tool: go" >&2; exit 1; }
  # Run outside this module, so go.mod and go.sum here are never read or written.
  info="$(cd "$TMP" && go mod download -json "$MODULE@$version")" || { echo "cannot download $MODULE@$version" >&2; exit 1; }
  dir="$(printf '%s\n' "$info" | sed -n 's/^[[:space:]]*"Dir": "\(.*\)",\{0,1\}$/\1/p' | head -1)"
  commit="$(printf '%s\n' "$info" | sed -n 's/^[[:space:]]*"Hash": "\(.*\)",\{0,1\}$/\1/p' | head -1)"
  [ -n "$dir" ] && [ -d "$dir" ] || { echo "go mod download gave no directory for $MODULE@$version" >&2; exit 1; }
fi

# fetch <path in tvt> <file> <to>: one file, as committed or as the module holds it.
fetch() {
  if [ -n "$dir" ]; then
    [ -f "$dir/$1/$2" ] || { echo "$MODULE@$version has no $1/$2" >&2; exit 1; }
    cp "$dir/$1/$2" "$3"
  else
    git -C "$src" show "HEAD:$1/$2" > "$3" || { echo "tvt $commit has no $1/$2" >&2; exit 1; }
  fi
}

# Fetch every set before anything here changes, so a missing file leaves the copies as they were.
n=0
while read -r src_path dest files; do
  [ -n "$src_path" ] || continue
  n=$((n + 1)); mkdir -p "$TMP/$n"
  # Only what is committed counts: the record names a commit, so the copy must be that commit's file.
  if [ -z "$dir" ] && [ -n "$(git -C "$src" status --porcelain -- "$src_path")" ]; then
    echo "$src has uncommitted changes under $src_path: commit them first" >&2; exit 1
  fi
  for f in $files; do fetch "$src_path" "$f" "$TMP/$n/$f"; done
  {
    printf '{\n'
    printf '  "module": "%s",\n' "$MODULE"
    printf '  "path": "%s",\n' "$src_path"
    printf '  "commit": "%s",\n' "$commit"
    printf '  "version": "%s",\n' "$version"
    printf '  "files": {\n'
    sep=""
    for f in $files; do
      printf '%s    "%s": "%s"' "$sep" "$f" "$(sha "$TMP/$n/$f")"
      sep=$',\n'
    done
    printf '\n  }\n}\n'
  } > "$TMP/$n/source.json"
done <<EOF_SETS
$SETS
EOF_SETS

n=0
while read -r src_path dest files; do
  [ -n "$src_path" ] || continue
  n=$((n + 1)); mkdir -p "$dest"
  for f in $files source.json; do cp "$TMP/$n/$f" "$dest/$f"; chmod 644 "$dest/$f"; done
  echo "Copied $files from $MODULE ${commit:-$version} into $dest."
done <<EOF_SETS
$SETS
EOF_SETS

echo "Now run: go test ./internal/prune/ ./internal/cli/ ./internal/lang/"
