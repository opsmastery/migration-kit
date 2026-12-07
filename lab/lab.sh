#!/usr/bin/env bash
# Drive the opsmk lab.  Usage: lab/lab.sh up|down|verify|validate|ps|logs
#
# Settings come from LAB_ENV (a file in lab/, default env.example). With
# LAB_HOST set, lab/ is copied to that host over SSH and the command runs there.
set -euo pipefail
cd "$(dirname "$0")"

cmd=${1:-}
LAB_ENV=${LAB_ENV:-env.example}
[ -f "$LAB_ENV" ] || { echo "lab: env file lab/$LAB_ENV not found" >&2; exit 2; }
set -a; . "./$LAB_ENV"; set +a

# LAB_ON_HOST marks the copy running on LAB_HOST, which reads the same env file.
if [ -n "${LAB_HOST:-}" ] && [ -z "${LAB_ON_HOST:-}" ]; then
  dir=${LAB_REMOTE_DIR:-opsmk-lab}
  rsync -a --delete --exclude '.env' ./ "$LAB_HOST:$dir/"
  # Non-login SSH shells miss Homebrew and Podman paths.
  exec ssh "$LAB_HOST" "export PATH=/usr/local/bin:/opt/homebrew/bin:/opt/podman/bin:\$PATH; cd '$dir' && LAB_ENV='$LAB_ENV' LAB_ON_HOST=1 ./lab.sh $*"
fi

if docker compose version >/dev/null 2>&1; then compose=(docker compose)
elif command -v docker-compose >/dev/null 2>&1; then compose=(docker-compose)
elif command -v podman >/dev/null 2>&1; then compose=(podman compose)
else echo "lab: no docker compose, docker-compose or podman found" >&2; exit 1
fi

# A credsStore whose helper is missing (Docker Desktop config left on a Podman
# host) makes every pull fail. Lab images are public, so use an empty config.
cfg=${DOCKER_CONFIG:-$HOME/.docker}/config.json
if [ -f "$cfg" ]; then
  helper=$(sed -n 's/.*"credsStore"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$cfg")
  if [ -n "$helper" ] && ! command -v "docker-credential-$helper" >/dev/null 2>&1; then
    DOCKER_CONFIG=$(mktemp -d); export DOCKER_CONFIG
    trap 'rm -rf "$DOCKER_CONFIG"' EXIT
    echo "lab: docker-credential-$helper not found; pulling public images without credentials" >&2
  fi
fi

files=(-f compose.yaml)
case "${LAB_MODE:-local}" in
  local) files+=(-f compose.backends.yaml) ;;
  external) files+=(-f compose.external.yaml) ;;
  *) echo "lab: LAB_MODE must be local or external" >&2; exit 2 ;;
esac
dc() { "${compose[@]}" --env-file "$LAB_ENV" "${files[@]}" "$@"; }

case "$cmd" in
  up)       dc run --rm validate && dc up -d --remove-orphans ;;
  down)     dc --profile tools down --remove-orphans ;;
  validate) dc run --rm validate ;;
  verify)   dc run --rm verify ;;
  ps)       dc ps ;;
  logs)     shift; dc logs --tail=100 "$@" ;;
  *) echo "usage: lab.sh up|down|verify|validate|ps|logs [service]" >&2; exit 2 ;;
esac
