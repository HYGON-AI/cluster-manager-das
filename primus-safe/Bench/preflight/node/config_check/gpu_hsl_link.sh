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
        legacy|LEGACY) return 1 ;;
    esac
    if command -v hy-smi >/dev/null 2>&1 || [ -d /opt/hyhal ] || [ -d /opt/dtk ]; then return 0; fi
    if grep -qsx "0x1002" /sys/class/drm/card*/device/vendor; then return 1; fi
    return 0
}
_primus_platform_text() {
    if _primus_hcu_display; then printf '%s' "$2"; else printf '%s' "$1"; fi
}
# END PRIMUS HCU DISPLAY ADAPTER

msg=$(nsenter --target 1 --mount --uts --ipc --net --pid -- dmesg | grep -i xgmi |grep "link error")
if [ -n "$msg" ]; then
  if _primus_hcu_display; then
    printf '%s\n' "$msg" | sed -E 's/[Xx][Gg][Mm][Ii]/HSL/g; s/\b[Aa][Mm][Dd][Gg][Pp][Uu]\b/HCU/g' 
  else
    printf '%s\n' "$msg"
  fi
  exit 1
fi
