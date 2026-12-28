#!/usr/bin/env bash
# Lint Perses dashboards written by "opsmk translate" with percli and the
# plugin schemas pinned by the same Perses release. Needs network on first
# run; tools are cached under .cache/ (gitignored).
#
#   scripts/lint-dashboards.sh <out-dir>     # lints <out-dir>/perses
set -euo pipefail

PERSES_VERSION=v0.55.1
# Name:version:sha256 of the release archive. Versions are from
# scripts/plugin/plugin.yaml in perses/perses at PERSES_VERSION. The Perses
# plugin releases publish no checksums, so these were taken from a download
# over https on 2026-12-12 (Loki and LogsTable on 2026-12-24): they catch a
# changed or swapped archive from then on, not one that was already bad then. Recompute them when a version moves.
PLUGINS="Prometheus:0.59.1:d23c335fa726d0eb41179d45ee825dafc1f6e93d869d7e7f708f16d880aef42c
TimeSeriesChart:0.14.1:cb5e1a435bb2f8c973c6b641dbaed3e6db352f6c24f843d9a26bd080db072bc7
StatChart:0.15.1:17b570bffced8f305a181a2163fbd70e789090c102c76cc69aabd582fcf51ad7
Markdown:0.13.1:d933f952abf01392af222249fb6f87fc668e6bac614791da6c4fdda3965867fc
BarChart:0.14.1:1fca5502fe6c32e52ef8f975e24ea91801bcdb4a9dd7ac62970bc9c847ad6e7f
Table:0.14.1:e7321cd4962da82efd75593bb46307a938286f7fa7ca19304d867bd11bf1acce
HeatMapChart:0.6.1:0574ac635670edcbf44ee2cccf85faecef37506cf8531938e257684f66a27b16
HistogramChart:0.13.1:bd7be694a950d9d88c1893799457129b372fa9921bfa40314281c50a7c418d4d
Loki:0.7.1:d20a9d9a86356a65db061d19c31fb461aab372221f709213ff23349dfd4b2d68
LogsTable:0.4.1:b901f404f6f083ad6538ca959999fba8c47ade59232291343f8696b0c9ac8682"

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
  name="${p%%:*}" rest="${p#*:}" ver="${rest%%:*}" want="${rest##*:}"
  dir="$cache/plugins/$name-$ver"
  [[ -d "$dir" ]] && continue
  lower="$(echo "$name" | tr '[:upper:]' '[:lower:]')"
  echo "lint-dashboards: fetching plugin $name $ver"
  rm -rf "$work/archive.tar.gz" "$work/plugin"
  mkdir -p "$work/plugin"
  curl -fsSL -o "$work/archive.tar.gz" "https://github.com/perses/plugins/releases/download/$lower/v$ver/$name-$ver.tar.gz"
  if command -v sha256sum >/dev/null; then
    got="$(sha256sum "$work/archive.tar.gz" | cut -d' ' -f1)"
  else
    got="$(shasum -a 256 "$work/archive.tar.gz" | cut -d' ' -f1)"
  fi
  if [[ "$got" != "$want" ]]; then
    echo "lint-dashboards: checksum mismatch for $name $ver: got $got" >&2
    exit 1
  fi
  tar -xzf "$work/archive.tar.gz" -C "$work/plugin"
  mv "$work/plugin" "$dir"
done

"$cache/bin/percli" lint -d "$out/perses" --plugin.path "$cache/plugins"
