#!/usr/bin/env bash
# Install the OpenSLO CLI (oslo) at a pinned version into .cache/
# (gitignored) and print its path. go install verifies the module against
# the Go checksum database, so no separate checksum is pinned here.
#
#   OSLO=$(scripts/install-oslo.sh)
set -euo pipefail

VERSION=0.13.0

root="$(cd "$(dirname "$0")/.." && pwd)"
dest="$root/.cache/oslo-$VERSION"
if [[ -x "$dest/oslo" ]]; then
  echo "$dest/oslo"
  exit 0
fi
mkdir -p "$dest"
CGO_ENABLED=0 GOBIN="$dest" go install "github.com/OpenSLO/oslo/cmd/oslo@v$VERSION" >&2
echo "$dest/oslo"
