#!/usr/bin/env bash

set -Eeuo pipefail

TAR=''
RUNTIME=auto

usage() {
  cat <<'EOF'
Usage: load-image.sh --tar FILE [--runtime auto|docker|nerdctl]

Loads the supplied image tar into the local node runtime. The caller is
responsible for loading the same tar on every target node.
EOF
}

while (($#)); do
  case "$1" in
    --tar) [[ $# -ge 2 ]] || { echo '--tar requires path' >&2; exit 1; }; TAR=$2; shift 2 ;;
    --runtime) [[ $# -ge 2 ]] || { echo '--runtime requires auto, docker or nerdctl' >&2; exit 1; }; RUNTIME=$2; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown argument: $1" >&2; exit 1 ;;
  esac
done

[[ -n "${TAR}" ]] || { echo 'TAR is required' >&2; exit 1; }
[[ -f "${TAR}" && ! -L "${TAR}" ]] || { echo "image tar must be a regular non-symlink file: ${TAR}" >&2; exit 1; }
[[ "${RUNTIME}" == auto || "${RUNTIME}" == docker || "${RUNTIME}" == nerdctl ]] || {
  echo '--runtime must be auto, docker or nerdctl' >&2
  exit 1
}

if [[ "${RUNTIME}" == auto ]]; then
  if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
    RUNTIME=docker
  elif command -v nerdctl >/dev/null 2>&1 && nerdctl --namespace k8s.io info >/dev/null 2>&1; then
    RUNTIME=nerdctl
  else
    echo 'cannot find an available docker or nerdctl runtime; pass --runtime explicitly' >&2
    exit 1
  fi
fi

case "${RUNTIME}" in
  docker)
    command -v docker >/dev/null 2>&1 || { echo 'docker is not installed' >&2; exit 1; }
    docker load -i "${TAR}"
    ;;
  nerdctl)
    command -v nerdctl >/dev/null 2>&1 || { echo 'nerdctl is not installed' >&2; exit 1; }
    nerdctl --namespace k8s.io load -i "${TAR}"
    ;;
esac

printf 'image tar loaded with %s: %s\n' "${RUNTIME}" "${TAR}"
