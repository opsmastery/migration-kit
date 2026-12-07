#!/usr/bin/env bash
# Fails if business content has leaked into the repository.
# Business material (pricing, prospects, go-to-market, partner terms) lives in
# the tool folder's business/ directory, outside this repo.
#
# Intentional exceptions go in .business-guard-allow, one "path:pattern" per line.
set -euo pipefail
cd "$(dirname "$0")/.."

PATTERN='pricing|price list|\$[0-9][0-9.]*[KkMmBb]\b|\$[0-9]{1,3}(,[0-9]{3})+|revenue|prospect|go-to-market|marketing|referral fee|partner licen[sc]e|business plan|willingness to pay|sales pipeline|design partner|VENDOR-TARGETS|BUSINESS-PLAN'

if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  files=$(git ls-files --cached --others --exclude-standard)
else
  files=$(find . -type f -not -path './.git/*' -not -path './bin/*' | sed 's#^\./##')
fi

hits=0
while IFS= read -r f; do
  [ -f "$f" ] || continue
  case "$f" in
    scripts/no-business-guard.sh|.business-guard-allow|LICENSE|NOTICE|go.sum) continue ;;
  esac
  out=$(grep -nIiE "$PATTERN" "$f" 2>/dev/null || true)
  [ -n "$out" ] || continue
  if [ -f .business-guard-allow ]; then
    while IFS= read -r rule; do
      [ -n "$rule" ] || continue
      case "$rule" in \#*) continue ;; esac
      rpath=${rule%%:*}; rpat=${rule#*:}
      [ "$rpath" = "$f" ] && out=$(printf '%s\n' "$out" | grep -viE "$rpat" || true)
    done < .business-guard-allow
  fi
  if [ -n "$out" ]; then
    printf '%s\n' "$out" | sed "s#^#$f:#"
    hits=1
  fi
done <<< "$files"

if [ "$hits" -ne 0 ]; then
  echo
  echo "no-business-guard: business-looking content found (see above)." >&2
  echo "Move it to ../business/ or, if it is genuinely technical, add a rule to .business-guard-allow." >&2
  exit 1
fi
echo "no-business-guard: clean"
