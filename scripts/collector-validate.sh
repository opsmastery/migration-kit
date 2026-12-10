#!/usr/bin/env bash
# Gate for opsmk collector-config (M4): every generated combination passes
# "otelcol validate" in the pinned contrib image (the lab's). Needs Docker.
# Placeholder values only: validate does not contact any backend.
set -euo pipefail
cd "$(dirname "$0")/.."
IMAGE="${OTELCOL_IMAGE:-docker.io/otel/opentelemetry-collector-contrib:0.166.0}"
DIR="$PWD/.cache/collector-matrix"
rm -rf "$DIR"
mkdir -p "$DIR"
OPSMK_COLLECTOR_MATRIX="$DIR" go test -count=1 -run TestWriteMatrix ./internal/collector >/dev/null

envfile="$DIR/placeholder.env"
cat > "$envfile" <<'ENV'
OPEN_METRICS_ENDPOINT=http://open.invalid:9009/otlp/v1/metrics
OPEN_LOGS_ENDPOINT=http://open.invalid:3100/otlp/v1/logs
OPEN_TRACES_ENDPOINT=http://open.invalid:4318/v1/traces
DD_API_KEY=placeholder-not-a-key
DD_SITE=datadoghq.com
NEW_RELIC_LICENSE_KEY=placeholder-not-a-key
NEW_RELIC_OTLP_ENDPOINT=https://otlp.nr-data.net
DT_ENDPOINT=https://placeholder.live.dynatrace.com
DT_API_TOKEN=placeholder-not-a-token
VENDOR_OTLP_ENDPOINT=https://vendor.invalid
VENDOR_OTLP_AUTHORIZATION=placeholder
OTEL_GATEWAY_TLS_CERT_FILE=/certs/placeholder.crt
OTEL_GATEWAY_TLS_KEY_FILE=/certs/placeholder.key
OTEL_GATEWAY_TLS_CA_FILE=/certs/placeholder-ca.crt
ENV

pass=0; fail=0
for d in "$DIR"/*/; do
  for f in gateway.yaml loadbalancer.yaml; do
    [ -f "$d$f" ] || continue
    if out=$(docker run --rm --env-file "$envfile" -v "$d:/cfg:ro" "$IMAGE" validate --config="/cfg/$f" 2>&1); then
      pass=$((pass+1))
    else
      fail=$((fail+1))
      echo "FAIL $(basename "$d")/$f"
      echo "$out" | tail -5 | sed 's/^/    /'
    fi
  done
done
echo "collector-validate: $pass passed, $fail failed"
[ "$fail" -eq 0 ]
