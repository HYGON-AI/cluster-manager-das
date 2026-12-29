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
set -e 

# Check required environment variables
if [ -z "$ROCM_VERSION" ]; then
  echo "Error: ROCM_VERSION environment variable is not set" >&2
  exit 1
fi

if [ -z "$GPU_ARCHS" ]; then
  echo "Error: GPU_ARCHS environment variable is not set" >&2
  exit 1
fi

TRANSFER_TAG=""
if [ "$ROCM_VERSION" = "6.4.3" ]; then
  TRANSFER_TAG="rocm-6.4.3"
elif [ "$ROCM_VERSION" = "7.0.3" ]; then
  TRANSFER_TAG="rocm-7.0.2"
elif [ "$ROCM_VERSION" = "7.2.0" ]; then
  TRANSFER_TAG="rocm-7.2.0"
else
  echo "Error: Unsupported ROCM_VERSION '$ROCM_VERSION'. Only 6.4.3, 7.0.3 and 7.2.0 are supported." >&2
  exit 1
fi

REPO_URL="https://github.com/ROCm/TransferBench.git"
cd /opt
rm -rf TransferBench
# Retry git clone on transient network errors (e.g. GnuTLS recv error, early EOF)
git config --global http.postBuffer 524288000
for i in 1 2 3 4 5; do
  if git clone --branch "$TRANSFER_TAG" --depth 1 "$REPO_URL"; then
    break
  fi
  echo "Attempt $i failed, retrying in 15s..."
  rm -rf TransferBench
  sleep 15
done
if [ ! -d "TransferBench" ]; then
  echo "Error: Failed to clone TransferBench after 5 attempts"
  exit 1
fi

cd "./TransferBench"
# GPU_ARCHS: gfx942 (mi300x/mi325x), gfx950 (mi355x)
echo "Building TransferBench with GPU_TARGETS=$GPU_ARCHS and ROCM_VERSION=$ROCM_VERSION"

if [ "$ROCM_VERSION" = "6.4.3" ]; then
  # ROCm 6.4.3: Build directly with hipcc since Makefile doesn't support GPU_TARGETS
  echo "Building TransferBench with --offload-arch=$GPU_ARCHS (direct hipcc)"
  /opt/rocm/bin/hipcc \
      --offload-arch="$GPU_ARCHS" \
      -I/opt/rocm/include \
      -I./src/header -I./src/client -I./src/client/Presets \
      -O3 \
      -lnuma -L/opt/rocm/lib -lhsa-runtime64 \
      src/client/Client.cpp \
      -o TransferBench \
      -lpthread -libverbs -DNIC_EXEC_ENABLED
else
  # ROCm 7.x: Use Makefile which supports GPU_TARGETS
  echo "Building TransferBench with make GPU_TARGETS=$GPU_ARCHS"
  CC=hipcc make GPU_TARGETS="$GPU_ARCHS"
fi

# Verify the build
echo "Verifying TransferBench GPU architecture:"
if _primus_hcu_display; then
  strings ./TransferBench | grep 'amdgcn.*gfx' | grep -oE 'gfx[0-9a-z]+'
else
  strings ./TransferBench | grep 'amdgcn.*gfx'
fi
