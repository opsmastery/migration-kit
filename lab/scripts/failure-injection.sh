#!/usr/bin/env bash
# M0 gate: the branching gateway keeps one backend fed while the other is
# down, and replays the outage to the downed backend from its sending queue.
# Runs on the host against the lab's local backends:
#
#   bash lab/scripts/failure-injection.sh
#
# With env.parity both metric branches go to a Prometheus (open: 19090,
# vendor stand-in: 19091). For each backend in turn:
#   1. measure both sides' sample rate for the lab's series (baseline);
#   2. stop the backend's container for OUTAGE (default 3m);
#   3. the other backend must keep at least 90% of its baseline rate, and the
#      gateway must show the outage (queued or failed points for that exporter);
#   4. start it again; after RECOVER (default 90s) it must hold at least 90%
#      of the samples for the outage window: the queue replayed them.
# Only the lab's own Prometheus containers are stopped. The lab is left on
# env.example afterwards.
set -euo pipefail
cd "$(dirname "$0")/../.."

outage=${OUTAGE:-180}
recover=${RECOVER:-90}
baseline=${BASELINE:-120}
min_ratio=${MIN_RATIO:-0.9}
# Lab data reaches Prometheus in bursts (the newest sample is normally up to
# about 50s old), so every count stops this far before "now".
lag=${INGEST_LAG:-60}
match='{service_namespace="opsmk-lab"}'
open_url=http://127.0.0.1:19090
vendor_url=http://127.0.0.1:19091
gateway_metrics=http://127.0.0.1:18888/metrics

# samples URL END SECONDS: lab samples stored for the SECONDS before END.
samples() {
  curl -fsS "$1/api/v1/query" \
    --data-urlencode "query=sum(count_over_time(${match}[$3s]))" \
    --data-urlencode "time=$2" |
    python3 -c 'import json,sys; r=json.load(sys.stdin)["data"]["result"]; print(int(float(r[0]["value"][1])) if r else 0)'
}

# exporter_trouble NAME: failed metric points (a counter since gateway
# start) plus queued batches for one exporter. Only its change over an
# outage means anything.
exporter_trouble() {
  curl -fsS "$gateway_metrics" | python3 -c '
import re, sys
name, total = sys.argv[1], 0.0
for line in sys.stdin:
    if line.startswith("#") or ("exporter=\"%s\"" % name) not in line:
        continue
    if re.match(r"otelcol_exporter_(queue_size|send_failed_metric_points)", line):
        total += float(line.rsplit(" ", 1)[1])
print(int(total))' "$1"
}

ready() {
  for _ in $(seq 1 60); do
    curl -fsS "$1/-/ready" >/dev/null 2>&1 && return 0
    sleep 2
  done
  echo "failure-injection: $1 not ready" >&2
  return 1
}

ratio_ok() { python3 -c 'import sys; a,b,m=map(float,sys.argv[1:]); sys.exit(0 if b>0 and a/b>=m else 1)' "$1" "$2" "$min_ratio"; }

trap 'docker start opsmk-lab-prometheus-1 opsmk-lab-prometheus-vendor-1 >/dev/null 2>&1 || true; LAB_ENV=env.example bash lab/lab.sh up >/dev/null 2>&1 || true' EXIT

echo "== lab on env.parity"
LAB_ENV=env.parity bash lab/lab.sh up >/dev/null
ready "$open_url"
ready "$vendor_url"
sleep $((baseline + lag)) # a full baseline window after the gateway restart

failed=0
# inject DOWN_NAME DOWN_URL DOWN_CONTAINER DOWN_EXPORTER UP_NAME UP_URL
inject() {
  local down=$1 down_url=$2 container=$3 exporter=$4 up=$5 up_url=$6
  echo "== $down backend down for ${outage}s; $up must keep receiving"
  local t0 base_up base_down
  t0=$(date +%s)
  base_up=$(samples "$up_url" $((t0 - lag)) "$baseline")
  base_down=$(samples "$down_url" $((t0 - lag)) "$baseline")
  local trouble_before
  trouble_before=$(exporter_trouble "$exporter")
  docker stop "$container" >/dev/null
  local t_down
  t_down=$(date +%s)
  sleep "$outage"
  local t_end trouble during_up
  t_end=$(date +%s)
  local trouble_after
  trouble_after=$(exporter_trouble "$exporter") # set -e stops on a failed scrape
  trouble=$((trouble_after - trouble_before))
  # Rate while down, from 15s after the stop (a batch may straddle it) to
  # $lag before now. Data the other branch's outage held up for longer than
  # the normal ingest lag shows as a shortfall.
  local span_up=$((t_end - t_down - 15 - lag))
  during_up=$(samples "$up_url" $((t_end - lag)) "$span_up")
  local want_up
  want_up=$(python3 -c "print(int($base_up * $span_up / $baseline))")
  echo "   $up: $during_up samples while $down was down (baseline rate gives $want_up)"
  echo "   gateway: failed points plus queued batches on $exporter rose by $trouble during the outage"
  if ! ratio_ok "$during_up" "$want_up"; then
    echo "   FAIL: $up lost data while $down was down"; failed=1
  fi
  if [ "$trouble" -le 0 ]; then
    echo "   FAIL: the gateway shows no outage on $exporter (was it really down?)"; failed=1
  fi

  docker start "$container" >/dev/null
  ready "$down_url"
  sleep "$recover"
  # The outage window, as both sides store it now.
  local span replay_down replay_up
  span=$((t_end - t_down))
  replay_down=$(samples "$down_url" "$t_end" "$span")
  replay_up=$(samples "$up_url" "$t_end" "$span")
  echo "   $down after recovery: $replay_down samples for the outage window ($up has $replay_up; $down's baseline was $base_down over ${baseline}s)"
  if ! ratio_ok "$replay_down" "$replay_up"; then
    echo "   FAIL: the queue did not replay the outage to $down"; failed=1
  fi
}

inject vendor "$vendor_url" opsmk-lab-prometheus-vendor-1 otlphttp/metrics-vendor open "$open_url"
inject open "$open_url" opsmk-lab-prometheus-1 otlphttp/metrics-open vendor "$vendor_url"

if [ "$failed" -ne 0 ]; then echo "failure-injection: FAILED"; exit 1; fi
echo "failure-injection: PASS"
