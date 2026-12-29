# Modified by Hygon Information Technology Co., Ltd., 2026.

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

#
# Copyright (C) 2025-2025, Advanced Micro Devices, Inc. All rights reserved.
# See LICENSE for license information.
#

echo "============== begin to install rocm-$ROCM_VERSION =============="
set -e

# Set the download URL and filename based on ROCM_VERSION
tag="$ROCM_VERSION"
if [ "$ROCM_VERSION" = "6.4.3" ]; then
  ROCM_INSTALL_FILE="amdgpu-install_6.4.60403-1_all.deb"
elif [ "$ROCM_VERSION" = "7.0.3" ]; then
  ROCM_INSTALL_FILE="amdgpu-install_7.0.3.70003-1_all.deb"
elif [ "$ROCM_VERSION" = "7.2.0" ]; then
  tag="7.2"
  ROCM_INSTALL_FILE="amdgpu-install_7.2.70200-1_all.deb"
else
  echo "Error: Unsupported ROCM_VERSION '$ROCM_VERSION'. Only 6.4.3, 7.0.3 and 7.2.0 are supported."
  exit 1
fi

UBUNTU_CODENAME="jammy"
if [ "$OS_VERSION" = "24.04" ]; then
  UBUNTU_CODENAME="noble"
fi

ROCM_INSTALL_URL="https://repo.radeon.com/amdgpu-install/$tag/ubuntu/$UBUNTU_CODENAME/$ROCM_INSTALL_FILE"

echo "$(_primus_platform_text "Downloading $ROCM_INSTALL_FILE..." "Downloading ROCm installer...")"
if ! wget -q "$ROCM_INSTALL_URL"; then
  echo "$(_primus_platform_text "Error: Failed to download $ROCM_INSTALL_URL" "Error: Failed to download the ROCm installer.")"
  exit 1
fi

echo "$(_primus_platform_text "Installing $ROCM_INSTALL_FILE..." "Installing ROCm package...")"
if _primus_hcu_display; then
  if ! apt update >/dev/null 2>&1 || ! apt install -y "./$ROCM_INSTALL_FILE" >/dev/null 2>&1; then
    echo "Error: Failed to install the ROCm package." >&2
    exit 1
  fi
else
  apt update > /dev/null
  if ! apt install -y "./$ROCM_INSTALL_FILE" > /dev/null; then
    echo "Error: Failed to install $ROCM_INSTALL_FILE"
    exit 1
  fi
fi

echo "Installing ROCm $ROCM_VERSION..."
if _primus_hcu_display; then
  if ! apt update >/dev/null 2>&1 || ! apt install -y rocm >/dev/null 2>&1; then
    echo "Error: Failed to install ROCm." >&2
    exit 1
  fi
else
  apt update > /dev/null
  apt install -y rocm > /dev/null
  if [ $? -ne 0 ]; then
    echo "Error: Failed to install ROCm"
    exit 1
  fi
fi

echo "Cleaning up..."
rm -f ./$ROCM_INSTALL_FILE
echo "============== install rocm-$ROCM_VERSION successfully =============="#
