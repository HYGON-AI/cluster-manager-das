#!/bin/bash
# Modified by Hygon Information Technology Co., Ltd., 2026.


#
# Copyright (C) 2025-2025, Advanced Micro Devices, Inc. All rights reserved.
# See LICENSE for license information.
#

# Try to get cmdline from nsenter first (for container environments)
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
if command -v nsenter &> /dev/null; then
  CMDLINE=`nsenter --target 1 --mount --uts --ipc --net --pid -- cat /proc/cmdline 2>/dev/null`
  if [ $? -ne 0 ]; then
    # Fall back to direct read if nsenter fails
    CMDLINE=`cat /proc/cmdline 2>/dev/null`
    if [ $? -ne 0 ]; then
      exit 2
    fi
  fi
else
  # Direct read if nsenter is not available
  CMDLINE=`cat /proc/cmdline`
fi
# Required flags
FOUND_PCI_REALLOC=0
FOUND_IOMMU_PT=0
# Optional flags (at least one required)
FOUND_GPU_IOMMU=0
FOUND_INTEL_IOMMU=0

for cmd in `echo $CMDLINE`
do
  if [[ "$cmd" == "pci=realloc=off" ]]; then
    FOUND_PCI_REALLOC=1
  fi
  if [[ "$cmd" == "iommu=pt" ]]; then
    FOUND_IOMMU_PT=1
  fi
  if [[ "$cmd" == "amd_iommu=on" ]]; then
    FOUND_GPU_IOMMU=1
  fi
  if [[ "$cmd" == "intel_iommu=on" ]]; then
    FOUND_INTEL_IOMMU=1
  fi
done

# Check required: pci=realloc=off
if [ $FOUND_PCI_REALLOC -ne 1 ]; then
  echo "pci=realloc=off is not configured in kernel boot args" >&2
  exit 1
fi

# Check that a supported IOMMU option is enabled (at least one)
if [ $FOUND_GPU_IOMMU -ne 1 ] && [ $FOUND_INTEL_IOMMU -ne 1 ] && [ $FOUND_IOMMU_PT -ne 1 ]; then
  echo "No supported IOMMU boot option is configured; consult the deployment documentation." >&2
  exit 1
fi

exit 0
