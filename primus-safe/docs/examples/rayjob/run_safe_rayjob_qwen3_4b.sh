#!/usr/bin/env bash
set -e

cd /path/to/hcu_example

export TMPDIR=/dev/shm
export TEMP=/dev/shm
export TMP=/dev/shm
export RAY_TMPDIR=/dev/shm/ray_tmp_hcu
export RAY_PORT=6379
export RAY_DASHBOARD_PORT=8265

source ./common_env.sh

# 当前为单 Head；训练驱动在 Head 中执行
export NODE_IP="${POD_IP:?Head POD_IP is missing}"
export RAY_HEAD_ADDRESS="${NODE_IP}:6379"
export SUBMIT_MODE=direct

export ACTOR_NUM_NODES=1
export ACTOR_NUM_GPUS_PER_NODE=4
export ROLLOUT_NUM_GPUS=4
export ROLLOUT_NUM_GPUS_PER_ENGINE=4

export MODEL_PATH=/path/to/model/qwen3-4B
export DATA_ROOT=/path/to/datasets
export SAVE_ROOT="/path/to/Qwen3-4B_slime_rayjob/${POD_NAME}"
export LOG_DIR="${SAVE_ROOT}/logs"

echo "Starting Slime training: ${RAY_HEAD_ADDRESS}"
exec bash ./run_qwen3_4b.sh --node-ip "$NODE_IP"
