#!/bin/sh
set -eu

: "${NAMESPACE:?KUTTL must provide NAMESPACE}"

SCRIPT_DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
CHART_DIR="$(CDPATH= cd -- "$SCRIPT_DIR/../../../.." && pwd)"

IMAGE_REPOSITORY="${DIORAMA_IMAGE_REPOSITORY:-diorama}"
IMAGE_TAG="${DIORAMA_IMAGE_TAG:-local}"
IMAGE_PULL_POLICY="${DIORAMA_IMAGE_PULL_POLICY:-IfNotPresent}"
EMQX_IMAGE_REPOSITORY="${DIORAMA_EMQX_IMAGE_REPOSITORY:-emqx}"
EMQX_IMAGE_TAG="${DIORAMA_EMQX_IMAGE_TAG:-5.8.8}"

helm upgrade --install diorama "$CHART_DIR" \
  --namespace "$NAMESPACE" \
  --wait \
  --timeout 240s \
  --set image.repository="$IMAGE_REPOSITORY" \
  --set image.tag="$IMAGE_TAG" \
  --set image.pullPolicy="$IMAGE_PULL_POLICY" \
  --set emqx.enabled=true \
  --set emqx.image.repository="$EMQX_IMAGE_REPOSITORY" \
  --set emqx.image.tag="$EMQX_IMAGE_TAG"
