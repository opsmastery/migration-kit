#!/usr/bin/env bash
# Import Grafana dashboards written by "opsmk translate --dashboards grafana"
# (or both) into a Grafana and read each one back. Defaults fit the lab (make lab-up).
#
#   scripts/grafana-import.sh <out-dir>
#   GRAFANA=http://127.0.0.1:13000 GRAFANA_AUTH=admin:admin scripts/grafana-import.sh <out-dir>
set -euo pipefail

out="${1:?usage: $0 <translate-output-dir>}"
url="${GRAFANA:-http://127.0.0.1:13000}"
auth="${GRAFANA_AUTH:-admin:admin}"
folder="opsmk-import-check"

shopt -s nullglob
dashboards=("$out"/grafana/*.json)
if [ ${#dashboards[@]} -eq 0 ]; then
  echo "grafana-import: no $out/grafana/*.json; run opsmk translate with --dashboards grafana or both" >&2
  exit 1
fi

# The credentials go to curl as a config on stdin, not as -u on the command
# line, where any local user could read them in the process list. printf is a
# shell builtin, so they are not in an argument list there either. A config
# file value escapes backslash and double quote.
cfg_auth="user = \"$(printf '%s' "$auth" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g')\""
api() { printf '%s\n' "$cfg_auth" | curl -fsS -K - -H 'Content-Type: application/json' "$@"; }

# One folder for the check, so the dashboards are easy to find and remove.
api -X POST "$url/api/folders" -d "{\"uid\":\"$folder\",\"title\":\"opsmk import check\"}" >/dev/null 2>&1 || true

n=0 fail=0
for f in "${dashboards[@]}"; do
  uid=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["uid"])' "$f")
  body=$(python3 -c 'import json,sys; print(json.dumps({"dashboard": json.load(open(sys.argv[1])), "folderUid": sys.argv[2], "overwrite": True}))' "$f" "$folder")
  if ! resp=$(api -X POST "$url/api/dashboards/db" -d "$body" 2>&1); then
    echo "FAIL import $f: $resp"; fail=$((fail+1)); continue
  fi
  if ! back=$(api "$url/api/dashboards/uid/$uid"); then
    echo "FAIL read back $uid"; fail=$((fail+1)); continue
  fi
  want=$(python3 -c 'import json,sys; print(len(json.load(open(sys.argv[1]))["panels"]))' "$f")
  got=$(printf '%s' "$back" | python3 -c 'import json,sys; print(len(json.load(sys.stdin)["dashboard"]["panels"]))')
  if [[ "$want" != "$got" ]]; then
    echo "FAIL $uid: wrote $want panels, Grafana holds $got"; fail=$((fail+1)); continue
  fi
  n=$((n+1))
done
echo "grafana-import: $n imported and read back, $fail failed (folder \"$folder\" in $url)"
[[ $fail -eq 0 ]]
