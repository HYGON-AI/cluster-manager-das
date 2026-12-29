# Modified by Hygon Information Technology Co., Ltd., 2026.

#
# Copyright (C) 2025-2025, Advanced Micro Devices, Inc. All rights reserved.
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
echo "$(_primus_platform_text "============== begin to install legacy AINIC Driver ==============" "============== begin to install HCU AINIC Driver ==============")"
set -e

WORKDIR="/opt"

cd ${WORKDIR}

# Check if AINIC_BUNDLE_PATH is set
if [ -z "${AINIC_BUNDLE_PATH}" ]; then
  echo "Error: AINIC_BUNDLE_PATH environment variable is not set"
  exit 1
fi

# Check if source tarball exists
if [ ! -f "${AINIC_BUNDLE_PATH}" ]; then
  echo "Error: AINIC bundle not found at ${AINIC_BUNDLE_PATH}"
  exit 1
fi

# Extract tarball name and directory name from full path
AINIC_TARBALL=$(basename "${AINIC_BUNDLE_PATH}")
AINIC_DIR="${AINIC_TARBALL%.tar.gz}"

cp ${AINIC_BUNDLE_PATH} ${WORKDIR}/
if [ $? -ne 0 ]; then
  echo "Error: Failed to copy AINIC bundle"
  exit 1
fi

# Extract AINIC bundle
tar zxf ${AINIC_TARBALL}
if [ $? -ne 0 ]; then
  echo "Error: Failed to extract ${AINIC_TARBALL}"
  exit 1
fi

# Extract host software package
cd ${AINIC_DIR}
tar zxf host_sw_pkg.tar.gz
if [ $? -ne 0 ]; then
  echo "Error: Failed to extract host_sw_pkg.tar.gz"
  exit 1
fi

# Run installation script
echo "Running AINIC installation script..."
cd host_sw_pkg

./install.sh --domain=user -y
if [ $? -ne 0 ]; then
  echo "Error: Failed to install AINIC driver."
  exit 1
fi

# Verify ionic_rdma module is available (only on host, not in Docker)
if [ ! -f /.dockerenv ] && ! grep -q docker /proc/1/cgroup 2>/dev/null; then
  echo "Verifying ionic_rdma kernel module..."
  if modinfo ionic_rdma &>/dev/null; then
    echo "ionic_rdma module installed successfully"
    # Load the module
    modprobe ionic_rdma || true
  else
    echo "Warning: ionic_rdma module not found after installation"
  fi
fi

# Cleanup
echo "Cleaning up temporary files..."
cd ${WORKDIR}
rm -f ${AINIC_TARBALL}
rm -rf ${AINIC_DIR}

echo "$(_primus_platform_text "============== install legacy AINIC Driver ${AINIC_DIR} successfully ==============" "============== install HCU AINIC Driver ${AINIC_DIR} successfully ==============")"
