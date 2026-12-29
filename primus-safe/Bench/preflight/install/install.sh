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
# END PRIMUS HCU DISPLAY ADAPTER
echo "============== begin to install preflight components =============="
set -e
set -o pipefail

# Change to script directory
cd "$(dirname "${BASH_SOURCE[0]}")" || exit 1

# Check if ROCM_VERSION is set
if [ -z "${ROCM_VERSION}" ]; then
  echo "Error: ROCM_VERSION environment variable is not set"
  exit 1
fi

export ROCM_VERSION=${ROCM_VERSION}
export GPU_ARCHS=${GPU_ARCHS}
export OS_VERSION=${OS_VERSION}
export OS_NAME=${OS_NAME}
echo "ROCM_VERSION: ${ROCM_VERSION}"
echo "GPU_ARCHS: ${GPU_ARCHS}"
echo "OS_VERSION: ${OS_VERSION}"
echo "OS_NAME: ${OS_NAME}"

# Function to run a script and check result
run_script() {
  local script=$1
  local display_script="$script"
  if [ "$script" = install_anp.sh ]; then display_script="$(_primus_platform_text "$script" "ANP installer")"; fi
  echo "----------------------------------------"
  echo "Executing $display_script..."
  if ! bash "$script"; then
    echo "Error: Failed to run $display_script"
    exit 1
  fi
  echo "$display_script completed successfully"
}

# Common scripts to run
COMMON_SCRIPTS=(
    "install_linux_tools.sh"
    "install_ior.sh"
    "install_fio.sh"
    "install_ucx.sh"
    "install_open_mpi.sh"
    "install_mpich.sh"
    "install_roc_blas.sh"
    "install_rocm_validation.sh"
    "install_transfer_bench.sh"
    "install_rccl_test.sh"
    "install_rdma_test.sh"
    "install_babel_stream.sh"
    "install_model_check.sh"
    "install_prepare_dataset.sh"
)

for script in "${COMMON_SCRIPTS[@]}"; do
  run_script "$script"
done

# Driver installation based on AINIC_BUNDLE_PATH
if [ -z "${AINIC_BUNDLE_PATH}" ]; then
  echo "AINIC_BUNDLE_PATH not set, installing bnxt driver..."
  run_script "install_bnxt_driver.sh"
else
  echo "$(_primus_platform_text "AINIC_BUNDLE_PATH set, installing AINIC driver and legacy ANP..." "AINIC_BUNDLE_PATH set, installing AINIC driver and HCU ANP...")"
  AINIC_SCRIPTS=(
    "install_ainic_driver.sh"
    "install_anp.sh"
  )
  for script in "${AINIC_SCRIPTS[@]}"; do
    run_script "$script"
  done
fi

echo "============== install preflight components successfully =============="