#!/bin/sh
# Modified by Hygon Information Technology Co., Ltd., 2026.


#
# Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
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
if [ "$WORKLOAD_KIND" != "Authoring" ]; then
  exit 0
fi
. /shared-data/utils.sh
install_if_not_exists openssh-server
if [ $? -eq 0 ]; then
  echo "openssh-server installation succeeded"
else
  echo "openssh-server installation failed"
fi

# curl is required below to fetch the AMD certificate setup script.
install_if_not_exists curl

if command -v bash >/dev/null 2>&1 && command -v curl >/dev/null 2>&1; then
  # Download and execute separately so curl failures are detected (a piped
  # `curl | bash` returns bash's exit code, masking a missing/failed curl).
  if curl -fsSL https://raw.githubusercontent.com/AMD-AGI/Primus-SaFE/main/Scripts/setup-certs/setup.sh -o /tmp/setup-certs.sh \
     && bash /tmp/setup-certs.sh >/dev/null; then
    echo "$(_primus_platform_text "INFO: AMD certificates installed successfully" "INFO: enterprise CA certificates installed successfully")"
  else
    echo "$(_primus_platform_text "WARN: setup-certs failed, AMD certificates may not be installed" "WARN: setup-certs failed, enterprise CA certificates may not be installed")"
  fi
  rm -f /tmp/setup-certs.sh
else
  echo "$(_primus_platform_text "WARN: bash or curl not found, skipping AMD certificate installation" "WARN: bash or curl not found, skipping enterprise CA certificate installation")"
fi