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
        legacy|LEGACY) return 1 ;;
    esac
    if command -v hy-smi >/dev/null 2>&1 || [ -d /opt/hyhal ] || [ -d /opt/dtk ]; then return 0; fi
    if grep -qsx "0x1002" /sys/class/drm/card*/device/vendor; then return 1; fi
    return 0
}
_primus_platform_text() {
    if _primus_hcu_display; then printf '%s' "$2"; else printf '%s' "$1"; fi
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
# END PRIMUS HCU DISPLAY ADAPTER
set -e

ANP_REPO="https://github.com/rocm/amd-anp.git"
ANP_DIR="anp"
ANP_VERSION="v1.3.0"
LIBIONIC_VERSION="54.0-184"
WORKDIR="/opt"

# Get AINIC_DRIVER_VERSION from environment or extract from AINIC_BUNDLE_PATH
if [ -z "${AINIC_DRIVER_VERSION}" ] && [ -n "${AINIC_BUNDLE_PATH}" ]; then
  # Extract version from filename like ainic_bundle_1.117.5-a-56.tar.gz -> 1.117.5-a-56
  AINIC_BUNDLE_FILENAME=$(basename "${AINIC_BUNDLE_PATH}")
  AINIC_DRIVER_VERSION=$(echo "${AINIC_BUNDLE_FILENAME}" | sed -n 's/ainic_bundle_\(.*\)\.tar\.gz/\1/p')
fi

if [ -z "${AINIC_DRIVER_VERSION}" ]; then
  echo "Error: AINIC_DRIVER_VERSION not specified and could not be extracted from AINIC_BUNDLE_PATH"
  exit 1
fi

echo "$(_primus_platform_text "============== begin to install legacy AINIC Network Plugin ${ANP_VERSION} ==============" "============== begin to install HCU ANP Network Plugin ${ANP_VERSION} ==============")"
echo "AINIC Driver Version: ${AINIC_DRIVER_VERSION}"

cd ${WORKDIR}

# Install dependencies - add the AINIC Pensando repository and install libionic-dev
echo "$(_primus_platform_text "Adding legacy AINIC pensando repository for driver version ${AINIC_DRIVER_VERSION}..." "Adding HCU AINIC pensando repository for driver version ${AINIC_DRIVER_VERSION}...")"

# Add repository with trusted=yes to bypass GPG signature verification
# This is consistent with using --allow-unauthenticated for apt-get install
echo "deb [arch=$(dpkg --print-architecture) trusted=yes] https://repo.radeon.com/amdainic/pensando/ubuntu/${AINIC_DRIVER_VERSION} jammy main" \
    > /etc/apt/sources.list.d/amdainic-pensando.list

apt-get update >/dev/null 2>&1
if [ $? -ne 0 ]; then
  echo "Warning: apt-get update had issues, continuing anyway..."
fi

echo "Installing libionic-dev=${LIBIONIC_VERSION}..."
apt-get install -y --allow-unauthenticated libionic-dev=${LIBIONIC_VERSION} >/dev/null 2>&1
if [ $? -ne 0 ]; then
  echo "Error: Failed to install libionic-dev=${LIBIONIC_VERSION}."
  exit 1
fi

# Clone the ANP repository (retry on transient network errors)
echo "$(_primus_platform_text "Cloning legacy ANP repository..." "Cloning HCU ANP repository...")"
rm -rf ${ANP_DIR}
git config --global http.postBuffer 524288000
for i in 1 2 3 4 5; do
  if _primus_display_run "ANP source download" git clone "${ANP_REPO}" "${ANP_DIR}" && cd "${ANP_DIR}" && _primus_display_run "ANP source version selection" git checkout -q "tags/${ANP_VERSION}"; then
    break
  fi
  echo "Attempt $i failed, retrying in 15s..." >&2
  cd ${WORKDIR}
  rm -rf ${ANP_DIR}
  sleep 15
done
if [ ! -d "${WORKDIR}/${ANP_DIR}" ]; then
  echo "$(_primus_platform_text "Error: Failed to clone legacy ANP repository after 5 attempts" "Error: Failed to clone HCU ANP repository after 5 attempts")" >&2
  exit 1
fi

cd ${WORKDIR}/${ANP_DIR}

# Modify Makefile for GPU architecture support
if [ -z "${GPU_ARCHS}" ]; then
  echo "Warning: GPU_ARCHS not set, defaulting to gfx950"
  GPU_ARCHS="gfx950"
fi

echo "Modifying Makefile for GPU architectures: ${GPU_ARCHS}..."
# Build CFLAGS line with all specified architectures
ARCH_FLAGS=""
for arch in ${GPU_ARCHS}; do
  ARCH_FLAGS="${ARCH_FLAGS} --offload-arch=${arch}"
done
sed -i "5a CFLAGS +=${ARCH_FLAGS}" ./Makefile
if [ $? -ne 0 ]; then
  echo "Error: Failed to modify Makefile"
  exit 1
fi

# Build
echo "$(_primus_platform_text "Building legacy ANP driver..." "Building HCU ANP driver...")"
export RCCL_HOME=/opt/rccl 
# RCCL_BUILD points to where RCCL is installed (with lib/ and include/ subdirectories)
if ! _primus_display_run "ANP driver build" make -j 16 MPI_INCLUDE=/opt/mpich/include/ \
           MPI_LIB_PATH=/opt/mpich/lib/ \
           ROCM_PATH=/opt/rocm \
           RCCL_HOME=/opt/rccl; then
  echo "$(_primus_platform_text "Error: Failed to build legacy ANP driver." "Error: Failed to build HCU ANP driver.")"
  exit 1
fi

# Create symlink librccl-anp.so <-> librccl-net.so if needed (RCCL looks for librccl-anp.so)
ANP_BUILD_DIR="${WORKDIR}/${ANP_DIR}/build"
cd ${ANP_BUILD_DIR}
if [ -f "librccl-anp.so" ] && [ ! -f "librccl-net.so" ]; then
  echo "Creating symlink: librccl-net.so -> librccl-anp.so"
  ln -sf librccl-anp.so librccl-net.so
elif [ -f "librccl-net.so" ] && [ ! -f "librccl-anp.so" ]; then
  echo "Creating symlink: librccl-anp.so -> librccl-net.so"
  ln -sf librccl-net.so librccl-anp.so
fi
# Create symlink libnccl-net.so -> librccl-net.so for NCCL-compatible plugin lookup
if [ -f "librccl-net.so" ] && [ ! -f "libnccl-net.so" ]; then
  echo "Creating symlink: libnccl-net.so -> librccl-net.so"
  ln -sf librccl-net.so libnccl-net.so
fi

echo "$(_primus_platform_text "============== install  legacy AINIC Network Plugin ${ANP_VERSION} successfully ==============" "============== install  HCU AINIC Network Plugin (hcu-anp) ${ANP_VERSION} successfully ==============")"
