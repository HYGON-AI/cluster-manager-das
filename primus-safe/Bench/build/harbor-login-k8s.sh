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
# docker login to Harbor using admin password from in-cluster secret (no static credentials in repo).
#
# Prerequisites: kubectl configured for the cluster where Harbor runs; secret harbor-core in ns harbor.
#
# Usage:
#   ./build/harbor-login-k8s.sh [REGISTRY_HOST]
#
# Specify the registry host as the first argument or with HARBOR_REGISTRY.
#

set -euo pipefail

REGISTRY_HOST="${1:-${HARBOR_REGISTRY:?Set HARBOR_REGISTRY or pass a registry host as the first argument}}"
SECRET_NS="${HARBOR_SECRET_NAMESPACE:-harbor}"
SECRET_NAME="${HARBOR_SECRET_NAME:-harbor-core}"
SECRET_KEY="${HARBOR_ADMIN_PASSWORD_KEY:-HARBOR_ADMIN_PASSWORD}"
ADMIN_USER="${HARBOR_ADMIN_USER:-admin}"

if ! command -v kubectl >/dev/null 2>&1; then
    echo "Error: kubectl not found" >&2
    exit 1
fi

PASS_B64=$(kubectl get secret "${SECRET_NAME}" -n "${SECRET_NS}" -o jsonpath="{.data.${SECRET_KEY}}" 2>/dev/null || true)
if [ -z "${PASS_B64}" ]; then
    echo "Error: could not read ${SECRET_KEY} from secret ${SECRET_NAME}/${SECRET_NS}" >&2
    exit 1
fi

PASS=$(echo "${PASS_B64}" | base64 -d)
printf '%s' "${PASS}" | _primus_display_run "Container registry login" docker login "${REGISTRY_HOST}" -u "${ADMIN_USER}" --password-stdin
if _primus_hcu_display; then
    echo "Container registry login succeeded."
else
    echo "Docker login succeeded for ${REGISTRY_HOST} as ${ADMIN_USER}"
fi
