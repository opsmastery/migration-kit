#!/usr/bin/env bash
# M3 gate: "opsmk parity ingest" passes on a clean dual-write lab and detects
# injected loss. Runs on the host (needs Go and the lab's local backends):
#
#   bash lab/scripts/parity-gate.sh
#
# 1. env.parity: both metric branches go to a Prometheus; all four ingest
#    checks must pass (unproven is not enough).
# 2. env.parity-loss: the open branch drops a fifth of the canary series;
#    ingest must fail, on the canary, counter and top-N checks.
# The lab is left on env.example afterwards.
set -euo pipefail
cd "$(dirname "$0")/../.."

window=${PARITY_WINDOW:-3m}
settle=${PARITY_SETTLE:-1m}
out=${PARITY_OUT:-.cache/parity-gate}
mkdir -p "$out"
go build -o "$out/opsmk" ./cmd/opsmk

ingest() {
  "$out/opsmk" parity ingest --emit --window "$window" --settle "$settle" \
    --open http://127.0.0.1:19090 --vendor http://127.0.0.1:19091 \
    --exporters otlphttp/metrics-open,otlphttp/metrics-vendor \
    --match '{service_namespace="opsmk-lab"}' --json "$out/$1.json"
}

up() {
  LAB_ENV="$1" bash lab/lab.sh up >/dev/null
  # Let the gateway restart and be scraped before the window starts.
  for _ in $(seq 1 30); do
    curl -fsS http://127.0.0.1:19091/-/ready >/dev/null 2>&1 && curl -fsS http://127.0.0.1:18888/metrics >/dev/null 2>&1 && break
    sleep 2
  done
  # Counters only compare once the restarted gateway has been up for more
  # than the check's restart margin (a minute) before the window starts.
  # Docker's start time, not the gateway's uptime metric: right after a
  # restart Prometheus still returns the old instance's last sample.
  started=$(docker inspect -f '{{.State.StartedAt}}' opsmk-lab-gateway-1)
  started=$(python3 -c 'import sys,datetime; print(int(datetime.datetime.fromisoformat(sys.argv[1][:26].rstrip("Z")+"+00:00").timestamp()))' "$started")
  wait=$(( started + 75 - $(date +%s) ))
  if [ "$wait" -gt 0 ]; then sleep "$wait"; fi
}

trap 'LAB_ENV=env.example bash lab/lab.sh up >/dev/null 2>&1 || true' EXIT

echo "== clean dual-write (env.parity): expect PASS"
up env.parity
if ! ingest clean; then echo "parity-gate: FAILED: the clean lab did not pass"; exit 1; fi
# ingest exits 0 for "unproven" too: the clean run must pass every check.
python3 - "$out/clean.json" <<'PY'
import json, sys
r = json.load(open(sys.argv[1]))
bad = [f'{c["name"]}={c["status"]}' for c in r["checks"] if c["status"] != "pass"]
need = {"canary", "exporter counters", "top-N series", "rejections"}
absent = need - {c["name"] for c in r["checks"]}
if r["status"] != "pass" or bad or absent:
    sys.exit(f"parity-gate: FAILED: the clean run is {r['status']}: {', '.join(bad + sorted(absent))}")
print("parity-gate: clean run passed all", len(r["checks"]), "checks")
PY

echo "== injected loss (env.parity-loss): expect FAIL"
up env.parity-loss
if ingest loss; then echo "parity-gate: FAILED: injected loss was not detected"; exit 1; fi
python3 - "$out/loss.json" <<'PY'
import json, sys
r = json.load(open(sys.argv[1]))
failed = {c["name"] for c in r["checks"] if c["status"] == "fail"}
need = {"canary", "exporter counters", "top-N series"}
missing = need - failed
if missing:
    sys.exit(f"parity-gate: FAILED: loss not caught by {sorted(missing)}")
print("parity-gate: loss detected by", ", ".join(sorted(failed)))
PY
echo "parity-gate: PASS"
