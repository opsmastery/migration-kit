#!/usr/bin/env bash
# Install promtool from the Prometheus release that matches the
# github.com/prometheus/prometheus module in go.mod, verified against the
# release's published SHA-256, into .cache/ (gitignored). Prints its path.
#
#   PROMTOOL=$(scripts/install-promtool.sh)
set -euo pipefail

VERSION=3.16.0 # go.mod: github.com/prometheus/prometheus v0.316.0

root="$(cd "$(dirname "$0")/.." && pwd)"
os="$(uname -s | tr '[:upper:]' '[:lower:]')"
arch="$(uname -m)"
case "$arch" in x86_64) arch=amd64 ;; aarch64) arch=arm64 ;; esac
platform="$os-$arch"
# From the release's sha256sums.txt. (A case, not an array: macOS has bash 3.2.)
case "$platform" in
  linux-amd64) want=68727009472a2c02e1ff7f062fd5b3e637285bffc8fc2d340c76fb449d6e0f34 ;;
  darwin-arm64) want=f7c71b553316f822bdd860a3ea527ebefb2f8e944e5b7dfd419ae2653cf3ba01 ;;
  *) echo "install-promtool: no pinned checksum for $platform" >&2; exit 1 ;;
esac

dest="$root/.cache/promtool-$VERSION-$platform"
if [[ -x "$dest/promtool" ]]; then
  echo "$dest/promtool"
  exit 0
fi
name="prometheus-$VERSION.$platform"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
curl -fsSL -o "$work/$name.tar.gz" "https://github.com/prometheus/prometheus/releases/download/v$VERSION/$name.tar.gz"
if command -v sha256sum >/dev/null; then
  got="$(sha256sum "$work/$name.tar.gz" | cut -d' ' -f1)"
else
  got="$(shasum -a 256 "$work/$name.tar.gz" | cut -d' ' -f1)"
fi
if [[ "$got" != "$want" ]]; then
  echo "install-promtool: checksum mismatch for $name.tar.gz: got $got" >&2
  exit 1
fi
tar -xzf "$work/$name.tar.gz" -C "$work" "$name/promtool"
mkdir -p "$(dirname "$dest")"
rm -rf "$dest.tmp"
mkdir -p "$dest.tmp"
mv "$work/$name/promtool" "$dest.tmp/promtool"
mv "$dest.tmp" "$dest"
echo "$dest/promtool"
