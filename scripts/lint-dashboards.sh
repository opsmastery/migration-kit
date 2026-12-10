#!/usr/bin/env bash
# Lint Perses dashboards written by "opsmk translate" with percli and the
# plugin schemas pinned by the same Perses release. Needs network on first
# run; tools are cached under .cache/ (gitignored).
#
#   scripts/lint-dashboards.sh <out-dir>     # lints <out-dir>/perses
set -euo pipefail

PERSES_VERSION=v0.55.1
# Versions from scripts/plugin/plugin.yaml in perses/perses at PERSES_VERSION.
PLUGINS="Prometheus:0.59.1 TimeSeriesChart:0.14.1 StatChart:0.15.1 Markdown:0.13.1 BarChart:0.14.1 Table:0.14.1 HeatMapChart:0.6.1 HistogramChart:0.13.1"

out="${1:?usage: $0 <translate-output-dir>}"
root="$(cd "$(dirname "$0")/.." && pwd)"
cache="$root/.cache/perses-$PERSES_VERSION"
mkdir -p "$cache/bin" "$cache/plugins"

if [[ ! -x "$cache/bin/percli" ]]; then
  echo "lint-dashboards: building percli $PERSES_VERSION"
  GOBIN="$cache/bin" go install "github.com/perses/perses/cmd/percli@$PERSES_VERSION"
fi
# A plugin is downloaded and extracted in a scratch directory outside the
# plugin path and moved into the cache only when both succeed, so a failed
# run never leaves a partial entry that later runs would skip.
mkdir -p "$cache/tmp"
work="$(mktemp -d "$cache/tmp/plugin.XXXXXX")"
trap 'rm -rf "$work"' EXIT
for p in $PLUGINS; do
  name="${p%%:*}" ver="${p##*:}"
  dir="$cache/plugins/$name-$ver"
  [[ -d "$dir" ]] && continue
  lower="$(echo "$name" | tr '[:upper:]' '[:lower:]')"
  echo "lint-dashboards: fetching plugin $name $ver"
  rm -rf "$work/archive.tar.gz" "$work/plugin"
  mkdir -p "$work/plugin"
  curl -fsSL -o "$work/archive.tar.gz" "https://github.com/perses/plugins/releases/download/$lower/v$ver/$name-$ver.tar.gz"
  tar -xzf "$work/archive.tar.gz" -C "$work/plugin"
  mv "$work/plugin" "$dir"
done

"$cache/bin/percli" lint -d "$out/perses" --plugin.path "$cache/plugins"
