#!/bin/sh
# M0 gate for the lab: the lab's synthetic data is visible through Grafana.
# Runs inside the curl image on the backend network (see compose.yaml, verify).
# Queries go through Grafana's data source proxy, so this proves the path
# gateway -> backend -> Grafana, not just that the backend holds data.
set -u

: "${GRAFANA_URL:?}" "${GRAFANA_USER:?}" "${GRAFANA_PASSWORD:?}"
: "${GRAFANA_METRICS_DS:?}" "${GRAFANA_LOGS_DS:?}"
TRACES_DS=${GRAFANA_TRACES_DS:-}
TIMEOUT=${VERIFY_TIMEOUT:-120}
SERVICE=opsmk-telemetrygen

proxy() { # proxy <ds-uid> <path> [curl --data-urlencode args...]
  ds=$1; path=$2; shift 2
  curl -sfG --max-time 10 -u "$GRAFANA_USER:$GRAFANA_PASSWORD" \
    "$GRAFANA_URL/api/datasources/proxy/uid/$ds$path" "$@"
}

check_metrics() {
  out=$(proxy "$GRAFANA_METRICS_DS" /api/v1/query \
    --data-urlencode "query=count(gen{job=\"opsmk-lab/$SERVICE\"})") || return 1
  echo "$out" | grep -q '"result":\[{'
}

check_logs() {
  out=$(proxy "$GRAFANA_LOGS_DS" /loki/api/v1/query \
    --data-urlencode "query=sum(count_over_time({service_name=\"$SERVICE\"}[5m]))") || return 1
  echo "$out" | grep -q '"result":\[{'
}

check_traces() {
  out=$(proxy "$TRACES_DS" /api/search \
    --data-urlencode "q={resource.service.name=\"$SERVICE\"}" \
    --data-urlencode "limit=1") || return 1
  echo "$out" | grep -q '"traceID"'
}

checks="metrics logs"
[ -n "$TRACES_DS" ] && checks="$checks traces"

rc=0
for c in $checks; do
  start=$(date +%s)
  until "check_$c"; do
    if [ $(( $(date +%s) - start )) -ge "$TIMEOUT" ]; then
      echo "verify: FAIL $c: no lab data via Grafana data source after ${TIMEOUT}s" >&2
      rc=1
      continue 2
    fi
    sleep 5
  done
  echo "verify: ok   $c visible in Grafana"
done
[ -n "$TRACES_DS" ] || echo "verify: skip traces (no trace data source configured)"
exit $rc
