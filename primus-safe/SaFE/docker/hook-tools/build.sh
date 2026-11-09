#!/usr/bin/env bash

set -euo pipefail

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
KUBECTL_BIN=${KUBECTL_BIN:-$(command -v kubectl)}
IMAGE=${IMAGE:-primus-safe/hook-tools:ssh-opensearch-20261022}
BUILD_DIR=$(mktemp -d)

cleanup() {
  rm -rf "$BUILD_DIR"
}
trap cleanup EXIT

kubectl_version=$($KUBECTL_BIN version --client=true -o json | sed -n 's/.*"gitVersion":"\([^"]*\)".*/\1/p')
cp "$SCRIPT_DIR/Dockerfile" "$BUILD_DIR/Dockerfile"
cp "$KUBECTL_BIN" "$BUILD_DIR/kubectl"

docker build \
  --build-arg "KUBECTL_VERSION=${kubectl_version:-unknown}" \
  -t "$IMAGE" \
  "$BUILD_DIR"

docker run --rm "$IMAGE" sh -ec '
  command -v kubectl
  command -v sh
  command -v ssh-keygen
  command -v jq
  ssh-keygen -q -t rsa -b 2048 -f /tmp/test-key -N ""
  ssh-keygen -y -f /tmp/test-key >/dev/null
  command -v base64
  command -v head
  command -v tr
'
