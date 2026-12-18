#!/usr/bin/env bash
# Source this in both Head and Worker initialization, before KubeRay starts Ray.
if [[ -f /opt/dtk/env.sh ]]; then
    source /opt/dtk/env.sh || return $?
fi
export VERL_PATH=/public/home/zhaoyu/zhougf/code/verl-das
export NET_TYPE="${NET_TYPE:-shca}"
export PYTHONPATH="${VERL_PATH}:${VERL_PATH}/third_party/verl:${VERL_PATH}/third_party/Megatron-LM:${VERL_PATH}/third_party/verl-SpeCo${PYTHONPATH:+:${PYTHONPATH}}"
export VLLM_CUDART_SO_PATH=/opt/dtk/hip/lib/libgalaxyhip.so
export PYTHONWARNINGS=ignore
export TRANSFORMERS_VERBOSITY=error
export PYTHONUNBUFFERED=1
export TMPDIR=/dev/shm
export TEMP=/dev/shm
export TMP=/dev/shm
export RAY_TMPDIR=/dev/shm/ray_tmp_hcu
mkdir -p "$RAY_TMPDIR" || return $?
