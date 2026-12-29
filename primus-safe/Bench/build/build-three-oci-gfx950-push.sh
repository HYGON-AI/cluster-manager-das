#!/bin/bash
# Modified by Hygon Information Technology Co., Ltd., 2026.

_primus_hcu_display() {
    case "${PRIMUS_SAFE_PLATFORM:-auto}" in
        hcu|HCU|hygon) return 0 ;;
        legacy|LEGACY) return 1 ;;
    esac
    if command -v hy-smi >/dev/null 2>&1 || [ -d /opt/hyhal ] || [ -d /opt/dtk ]; then return 0; fi
    if grep -qsx "0x1002" /sys/class/drm/card*/device/vendor; then return 1; fi
    return 0
}
_primus_display_run() {
    _primus_label=$1
    shift
    if ! _primus_hcu_display; then "$@"; return $?; fi
    _primus_log=$(umask 077; mktemp "${TMPDIR:-/tmp}/primus-command.XXXXXX") || return 1
    if "$@" >"$_primus_log" 2>&1; then
        rm -f -- "$_primus_log"
        printf '%s completed.\n' "$_primus_label"
    else
        _primus_rc=$?
        printf '%s failed (exit %s); private diagnostics: %s\n' "$_primus_label" "$_primus_rc" "$_primus_log" >&2
        return "$_primus_rc"
    fi
}

#
# Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
# See LICENSE for license information.
#
# Build and push bench / pytorch / full images (ROCm 7.0.3, gfx950, oci 22.04).
# No registry credentials in this script; run harbor-login-k8s.sh (or docker login) first.
#
# Environment:
#   HARBOR_REGISTRY   required: registry host, with port if needed
#   HARBOR_PROJECT    default primussafe
#   TAG_SUFFIX        default current YYYYMMDDHHMM (same suffix for all three images)
#   AINIC_BUNDLE      path to ainic_bundle*.tar.gz (optional; skip --ainic if unset/empty)
#

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BENCH_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"

HARBOR_REGISTRY="${HARBOR_REGISTRY:?Set HARBOR_REGISTRY to the target registry host}"
HARBOR_PROJECT="${HARBOR_PROJECT:-primussafe}"
TAG_SUFFIX="${TAG_SUFFIX:-$(date +%Y%m%d%H%M)}"

ROCM_VER="${ROCM_VER:-7.0.3}"
GPU_ARCH="${GPU_ARCH:-gfx950}"
OS_NAME="${OS_NAME:-oci}"
OS_VER="${OS_VER:-22.04}"

AINIC_ARGS=()
if [ -n "${AINIC_BUNDLE:-}" ] && [ -f "${AINIC_BUNDLE}" ]; then
    AINIC_ARGS=(--ainic "${AINIC_BUNDLE}")
elif [ -f "${BENCH_DIR}/preflight/install/ainic_bundle_1.117.5-a-56.tar.gz" ]; then
    AINIC_ARGS=(--ainic "${BENCH_DIR}/preflight/install/ainic_bundle_1.117.5-a-56.tar.gz")
fi

PREFIX="${HARBOR_REGISTRY}/${HARBOR_PROJECT}/primusbench"
TAG_MID="multi-rocm703-gfx950-oci-${TAG_SUFFIX}"

for T in bench pytorch full; do
    echo "========== ${T} =========="
    _primus_display_run "Training image build and push" "${SCRIPT_DIR}/build.sh" \
        --target "${T}" \
        --rocm "${ROCM_VER}" \
        --gpu "${GPU_ARCH}" \
        --os "${OS_NAME}" \
        --os-version "${OS_VER}" \
        "${AINIC_ARGS[@]}" \
        --tag "${PREFIX}:${T}-${TAG_MID}" \
        --push
done

if _primus_hcu_display; then
    echo "All three training images pushed successfully."
else
    echo "All three images pushed under ${PREFIX} with suffix ${TAG_MID}"
fi
