#!/bin/sh
set -eu

: "${NAMESPACE:?KUTTL must provide NAMESPACE}"

kubectl -n "$NAMESPACE" rollout status deploy/diorama-emqx --timeout=120s
kubectl -n "$NAMESPACE" rollout status deploy/diorama --timeout=120s

curl_image="${DIORAMA_CURL_IMAGE:-curlimages/curl:8.10.1}"
curl_attempt=0

service_curl() {
  curl_attempt=$((curl_attempt + 1))
  name="diorama-health-$$-$curl_attempt"
  kubectl -n "$NAMESPACE" run "$name" \
    --attach \
    --rm \
    --quiet \
    --restart=Never \
    --pod-running-timeout=120s \
    --image="$curl_image" \
    --command -- curl -fsS "$1"
}

for _ in $(seq 1 60); do
  if service_curl "http://diorama:8080/healthz" >/dev/null 2>&1; then
    break
  fi
  sleep 1
done

service_curl "http://diorama:8080/healthz" | grep '"status":"ok"'
service_curl "http://diorama:8080/readyz" | grep '"ready":true'
service_curl "http://diorama:8080/sim/gateways" | grep '"gatewayId":"gw-alpha-001"'
