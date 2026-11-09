#!/bin/bash
# Modified by Hygon Information Technology Co., Ltd., 2026.


#
# Copyright (c) 2025, Advanced Micro Devices, Inc. All rights reserved.
# See LICENSE for license information.
#

# BEGIN PRIMUS HCU DISPLAY ADAPTER
# Explicit platform selection preserves legacy output; automatic mode detects vendor tools.
_primus_hcu_display() {
    case "${PRIMUS_SAFE_PLATFORM:-auto}" in
        hcu|HCU|hygon) return 0 ;;
        amd|AMD) return 1 ;;
    esac
    if command -v hy-smi >/dev/null 2>&1 || [ -d /opt/hyhal ] || [ -d /opt/dtk ]; then return 0; fi
    if [ -d /sys/module/amdgpu ]; then return 1; fi
    return 0
}
_primus_platform_text() {
    if _primus_hcu_display; then printf '%s' "$2"; else printf '%s' "$1"; fi
}
# END PRIMUS HCU DISPLAY ADAPTER
_primus_dependency_probe() {
    if _primus_hcu_display; then
        if "$@" 2>/dev/null; then return 0; else
            local status=$?
            printf '%s\n' 'Unable to check SMI command availability in the host namespace.' >&2
            return "$status"
        fi
    else
        "$@"
    fi
}
_primus_dependency_probe nsenter --target 1 --mount --uts --ipc --net --pid -- ls /usr/bin/amd-smi > /dev/null
if [ $? -ne 0 ]; then
  exit 2
fi

if smi_output=$(nsenter --target 1 --mount --uts --ipc --net --pid -- /usr/bin/amd-smi bad-pages 2>&1); then
  msg=$(printf '%s\n' "$smi_output" | grep "Address:" || true)
  if [ -n "$msg" ]; then
    echo "$(_primus_platform_text "amd-smi bad-pages detected, $msg" "HCU bad pages detected, $msg")"
    exit 1
  fi
else
  if _primus_hcu_display; then
    echo "Unable to query HCU bad pages." >&2
  else
    printf '%s\n' "$smi_output" >&2
  fi
  exit 2
fi
