#!/usr/bin/env bash
# Live ingest parity against Datadog: the lab gateway dual-writes a canary to
# the lab's Prometheus and to Datadog, and "opsmk parity ingest --vendor
# datadog" counts it on both sides. Needs, in the shell (never in a file):
#
#   DATADOG_API_KEY   sends the canary and reads it back
#   DATADOG_APP_KEY   with timeseries_query, reads it back
#   DD_SITE           optional, default datadoghq.com
#
#   bash lab/scripts/datadog-canary.sh
#
# Cost: the canary is CANARY_SERIES custom-metric series (default 10) for
# one run tag, sent for CANARY_WINDOW (default 5m). The lab is left on
# env.example afterwards.
set -euo pipefail
cd "$(dirname "$0")/../.."

: "${DATADOG_API_KEY:?export DATADOG_API_KEY first}"
: "${DATADOG_APP_KEY:?export DATADOG_APP_KEY first}"
site=${DD_SITE:-datadoghq.com}
window=${CANARY_WINDOW:-5m}
settle=${CANARY_SETTLE:-3m}
series=${CANARY_SERIES:-10}
out=${CANARY_OUT:-.cache/datadog-canary}
mkdir -p "$out"

# Check the key before starting anything. The header goes through a file
# descriptor, so the key is not on any command line.
if ! curl -fsS -o /dev/null -H @<(printf 'DD-API-KEY: %s\n' "$DATADOG_API_KEY") "https://api.$site/api/v1/validate"; then
  echo "datadog-canary: the API key is not valid for $site" >&2
  exit 1
fi

go build -o "$out/opsmk" ./cmd/opsmk

restore() { DD_API_KEY= LAB_ENV=env.example bash lab/lab.sh up >/dev/null 2>&1 || true; }
trap restore EXIT

echo "== gateway: vendor metrics branch to Datadog ($site)"
DD_API_KEY=$DATADOG_API_KEY DD_SITE=$site LAB_ENV=env.datadog bash lab/lab.sh up >/dev/null
for _ in $(seq 1 30); do
  curl -fsS http://127.0.0.1:19090/-/ready >/dev/null 2>&1 && curl -fsS http://127.0.0.1:18888/metrics >/dev/null 2>&1 && break
  sleep 2
done
# The exporter-counter check needs the restarted gateway up for over a minute
# before the window starts (see parity-gate.sh).
started=$(docker inspect -f '{{.State.StartedAt}}' opsmk-lab-gateway-1)
started=$(python3 -c 'import sys,datetime; print(int(datetime.datetime.fromisoformat(sys.argv[1][:26].rstrip("Z")+"+00:00").timestamp()))' "$started")
wait=$(( started + 75 - $(date +%s) ))
if [ "$wait" -gt 0 ]; then sleep "$wait"; fi

echo "== canary: $series series for $window, then $settle to settle"
# ingest exits non-zero on a failed check; the summary below decides.
"$out/opsmk" parity ingest --emit --window "$window" --settle "$settle" --canary-series "$series" \
  --open http://127.0.0.1:19090 --vendor datadog \
  --exporters otlphttp/metrics-open,datadog/metrics-vendor \
  --match '{service_namespace="opsmk-lab"}' --json "$out/ingest.json" || true

# The run is good when the canary and the exporter counters pass. Top-N is
# unproven on Datadog by design.
python3 - "$out/ingest.json" <<'PY'
import json, sys
r = json.load(open(sys.argv[1]))
by = {c["name"]: c for c in r["checks"]}
for c in r["checks"]:
    print(f'  {c["status"]:9} {c["name"]}: {c["summary"]}')
bad = [n for n in ("canary", "exporter counters") if by.get(n, {}).get("status") != "pass"]
if bad:
    sys.exit("datadog-canary: FAILED: " + ", ".join(bad))
print("datadog-canary: canary and exporter counters passed on Datadog")
PY
exit 0
