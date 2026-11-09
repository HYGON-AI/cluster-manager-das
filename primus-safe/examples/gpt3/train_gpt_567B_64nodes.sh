#!/usr/bin/env bash
set -euo pipefail
# PRIMUSBENCH_FIXED_TORCHRUN_V1
: "${profiling:=}"
: "${launch_with_binding:=}"
: "${WANDB_API_KEY:=}"
: "${WANDB_PROJECT:=}"
: "${WANDB_NAME:=}"

for para in $*
do
    if [[ $para == --data_path* ]];then
        data_path=${para#*=}
    elif [[ $para == --tokenizer_path* ]];then
        tokenizer_path=${para#*=}
    elif [[ $para == --checkpoint_path* ]];then
        checkpoint_path=${para#*=}
    elif [[ $para == --launch_with_binding* ]];then
        launch_with_binding=${para#*=}
    elif [[ $para == --profiling* ]];then
        profiling=${para#*=}
    fi
done

# data path
DATA_PATH=${DATASET_PATH:?"DATASET_PATH is required"}
TOKENIZER_MODEL_PATH=${TOKENIZER_PATH:?"TOKENIZER_PATH is required"}
CHECKPOINT_PATH=${CHECKPOINT_PATH:?"CHECKPOINT_PATH is required"}

# default env
# Fixed-membership torchrun inputs supplied by PrimusBench.
: "${NNODES:?NNODES is required}"
: "${NODE_RANK:?NODE_RANK is required}"
: "${MASTER_ADDR:?MASTER_ADDR is required}"
: "${MASTER_PORT:?MASTER_PORT is required}"
# Compatibility input; the HCU allocation takes precedence.
: "${PRIMUSBENCH_ASSIGNED_HCU_COUNT:=${PRIMUSBENCH_ASSIGNED_DCU_COUNT:-}}"
: "${PRIMUSBENCH_ASSIGNED_HCU_COUNT:?allocation proof is required}"
NPROC_PER_NODE=${NPROC_PER_NODE:-${PRIMUSBENCH_ASSIGNED_HCU_COUNT}}
if (( NNODES < 1 || NODE_RANK < 0 || NODE_RANK >= NNODES || NPROC_PER_NODE < 1 )); then
    echo "invalid fixed torchrun topology" >&2
    exit 2
fi
if (( NPROC_PER_NODE > PRIMUSBENCH_ASSIGNED_HCU_COUNT )); then
    echo "NPROC_PER_NODE exceeds the attested HCU allocation" >&2
    exit 2
fi
WORLD_SIZE=$((NNODES * NPROC_PER_NODE))
RANK=0
LOCAL_RANK=0
CURRENT_DIR=$( cd "$( dirname "$0" )" && pwd )
MEGATRON_PATH=$( dirname $( dirname ${CURRENT_DIR}))
source "${MEGATRON_PATH}/requirements/env.sh"
export GLOG_minloglevel=3
export CUDA_DEVICE_MAX_CONNECTIONS=1
export HSA_FORCE_FINE_GRAIN_PCIE=1
export OMP_NUM_THREADS=1
export GPU_MAX_HW_QUEUES=10
export PYTHONPATH=${MEGATRON_PATH}/Megatron-LM:$PYTHONPATH

# enable BatchLinear
export GROUPED_GEMM_BatchLinear=1

DISTRIBUTED_ARGS=(
)

MODEL_ARGS=(
    --use-mcore-models
    --disable-bias-linear
    --seq-length 8192
    --max-position-embeddings 32768
    --num-layers 64
    --hidden-size 8192
    --ffn-hidden-size 32768
    --num-attention-heads 64
    --init-method-std 0.01
    --attention-dropout 0.0
    --hidden-dropout 0.0
    --normalization RMSNorm
    --position-embedding-type rope
    --untie-embeddings-and-output-weights
    --no-masked-softmax-fusion
    --no-position-embedding
    --rotary-base 1000000
    --ckpt-format torch
    --use-quantize-comm
    --combined-1f1b
    --combined-1f1b-recipe ep_a2a
)

MOE_ARGS=(
    --num-experts 16
    --moe-router-topk 2
    --moe-router-load-balancing-type aux_loss
    --moe-aux-loss-coeff 1e-2
    --moe-token-dispatcher-type alltoall
    #--moe-expert-capacity-factor 1
    #--moe-pad-expert-input-to-capacity
    --moe-permute-fusion
    --moe-grouped-gemm
)

DATA_ARGS=(
    --tokenizer-type Llama2Tokenizer
    --tokenizer-model ${TOKENIZER_MODEL_PATH}
    --data-path ${DATA_PATH}
    --split 98,2,0
)

TRAINING_ARGS=(
    --micro-batch-size 1
    --global-batch-size 64
    --lr 1e-4
    --train-iters ${MODEL_TRAIN_ITERS:-20}
    --lr-decay-iters 10000
    --lr-decay-style cosine
    --min-lr 1.0e-6
    --weight-decay 0.1
    --lr-warmup-iters 2000
    --clip-grad 1.0
    --bf16
    --overlap-param-gather
    --overlap-grad-reduce
)

MODEL_PARALLEL_ARGS=(
    --tensor-model-parallel-size 8
    --pipeline-model-parallel-size 16
    --expert-model-parallel-size 4
    --expert-tensor-parallel-size 8
    --context-parallel-size 1
    --num-layers-per-virtual-pipeline-stage 2
    --use-distributed-optimizer
    --sequence-parallel
)

LOGGING_ARGS=(
    --log-throughput \
    --log-interval 1 \
    --save-interval 100000 \
    --eval-interval 10000 \
    --eval-iters 5 \
    #--save $CHECKPOINT_PATH \
    #--load $CHECKPOINT_PATH \
    --tensorboard-dir "${CHECKPOINT_PATH}/tensorboard" \
    --no-load-optim \
    --no-load-rng \
    --no-save-optim
)

TORCH_PROFIE_ARGS=(
    --profile
    --profile-ranks 0 1 2 3 4 5 6 7
    --profile-step-start 3
    --profile-step-end 4
    --profile-dir torch_prof_gpt_64nodes_tp8-pp16-ep4-etp8-cp1-vp2
    --use-pytorch-profiler
)

HIP_PROFIE_ARGS=(
    --profile
    --profile-ranks 0 1 2 3 4 5 6 7
    --profile-step-start 4
    --profile-step-end 5
    --use-hip-profiler
)

if [ -n "${WANDB_API_KEY}" ]; then
    LOGGING_ARGS+=(
        --wandb-project ${WANDB_PROJECT:-"GPT"}
        --wandb-exp-name ${WANDB_NAME:-"GPT_567B"}
    )
fi

APP="python3 -u ${MEGATRON_PATH}/pretrain_gpt.py \
    ${DISTRIBUTED_ARGS[@]} \
    ${MODEL_ARGS[@]} \
    ${MOE_ARGS[@]} \
    ${DATA_ARGS[@]} \
    ${TRAINING_ARGS[@]} \
    ${MODEL_PARALLEL_ARGS[@]} \
    ${LOGGING_ARGS[@]} \
    "

CHECKPOINT_ARGS=()
if [[ "${MODEL_ENABLE_CHECKPOINT:-false}" == "true" ]]; then
    CHECKPOINT_ARGS+=(--load "${CHECKPOINT_PATH}")
fi
if [[ "${MODEL_ENABLE_SAVE:-false}" == "true" ]]; then
    : "${MODEL_CHECKPOINT_SAVE_PATH:?MODEL_CHECKPOINT_SAVE_PATH is required when save is enabled}"
    CHECKPOINT_ARGS+=(--save "${MODEL_CHECKPOINT_SAVE_PATH}")
fi
APP+=" ${CHECKPOINT_ARGS[*]}"

if [[ $profiling == "torch" ]]; then
    APP+=" ${TORCH_PROFIE_ARGS[@]}"
elif [[ $profiling == "hip" ]]; then
    mkdir -p hip_prof_data
    APP+=" ${HIP_PROFIE_ARGS[@]}"
    APP="hipprof -d hip_prof_data --hip-trace --trace-off ${APP}"
fi

# Direct fixed-membership torchrun; no MPI or run_*.sh wrapper.
if [[ "${profiling:-}" == "hip" ]]; then
    echo "hipprof wrapping is disabled in guided PrimusBench" >&2
    exit 2
fi
read -r -a PRIMUSBENCH_APP <<< "${APP}"
if [[ "${PRIMUSBENCH_APP[0]:-}" == "python" || "${PRIMUSBENCH_APP[0]:-}" == "python3" ]]; then
    PRIMUSBENCH_APP=("${PRIMUSBENCH_APP[@]:1}")
    if [[ "${PRIMUSBENCH_APP[0]:-}" == "-u" ]]; then
        PRIMUSBENCH_APP=("${PRIMUSBENCH_APP[@]:1}")
    fi
fi
echo "PrimusBench torchrun: nodes=${NNODES}, node_rank=${NODE_RANK}, processes_per_node=${NPROC_PER_NODE}"
exec torchrun \
    --nnodes="${NNODES}" \
    --node_rank="${NODE_RANK}" \
    --nproc_per_node="${NPROC_PER_NODE}" \
    --master_addr="${MASTER_ADDR}" \
    --master_port="${MASTER_PORT}" \
    --rdzv_backend=static \
    --max_restarts=0 \
    "${PRIMUSBENCH_APP[@]}"
