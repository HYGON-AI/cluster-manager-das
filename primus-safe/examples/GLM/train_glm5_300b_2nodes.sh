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
export PYTHONPATH=${MEGATRON_PATH}:$PYTHONPATH

# enable BatchLinear
export NVTE_USE_HIPBLASLT_GROUPEDGEMM=1
export NVTE_OVERLAP_GRAD_REDUCE=1

export RCCL_MODEL_MATCHING_DISABLE=1
export TRITON_HOME=/tmp/fugx1

# DATA_PATH="/public/home/fugx1/datasets/oscar-1GB-head/alpaca_text_document"  
# TOKENIZER_MODEL_PATH="/public/home/fugx1/datasets/llama2_7b_hf/tokenizer.model"

# export LD_LIBRARY_PATH=/public/home/fugx1/yilai/rocblas-install/lib:$LD_LIBRARY_PATH
export LD_LIBRARY_PATH=/public/home/evt_fugx1/requirements/hipblaslt-install/lib:$LD_LIBRARY_PATH


DISTRIBUTED_ARGS=(
    --distributed-timeout-minutes 60
    --distributed-backend nccl
)

MODEL_ARGS=(
    --use-mcore-models
    --disable-bias-linear
    --seq-length 4096
    --max-position-embeddings 4096
    --num-layers 16
    --moe-layer-freq 1 # [0]*3+[1]*42
    --hidden-size 4096
    --ffn-hidden-size 12288
    --num-attention-heads 64
    --init-method-std 0.01
    --attention-dropout 0.0
    --hidden-dropout 0.0
    --normalization RMSNorm
    --norm-epsilon 1e-5
    --position-embedding-type rope
    --swiglu
    --untie-embeddings-and-output-weights
    --rotary-base 10000
    --use-flash-attn
    --multi-latent-attention
    --enable-experimental
    --no-check-for-nan-in-loss-and-grad
    --cross-entropy-loss-fusion
    --cross-entropy-fusion-impl te
    --manual-gc
    --manual-gc-interval 20
    --no-create-attention-mask-in-dataloader
    --kv-channels 128
    --make-vocab-size-divisible-by 3232
    --qk-layernorm
    --q-lora-rank 1536
    --kv-lora-rank 512
    --qk-head-dim 128
    --qk-pos-emb-head-dim 64
    --v-head-dim 128
    --rotary-scaling-factor 1
    --mscale 1.0
    --mscale-all-dim 1.0
    --mtp-num-layers 1
    --mtp-loss-scaling-factor 0.3
)

MOE_ARGS=(
    --num-experts 32
    --moe-aux-loss-coeff 1e-4
    # --moe-enable-deepep
    # --moe-deepep-num-sms 48
    --moe-token-dispatcher-type alltoall # flex
    --moe-ffn-hidden-size 1536
    --moe-shared-expert-intermediate-size 1536
    --moe-router-topk 8
    --moe-router-topk-scaling-factor 2.5
    --moe-router-dtype fp32
    --moe-router-pre-softmax
    --moe-router-score-function sigmoid
    --moe-router-enable-expert-bias
    --moe-router-bias-update-rate 1e-3
    --moe-router-load-balancing-type seq_aux_loss
    --moe-router-fusion
    --moe-router-force-load-balancing
    --moe-permute-fusion
    --moe-grouped-gemm
)

DATA_ARGS=(
    --tokenizer-type Llama2Tokenizer
    --tokenizer-model ${TOKENIZER_MODEL_PATH}
    --data-path ${DATA_PATH}
    --split 949,50,1
    --num-workers 6
    --no-mmap-bin-files
)

TRAINING_ARGS=(
    --train-iters ${MODEL_TRAIN_ITERS:-20}
    --micro-batch-size 1
    --global-batch-size 64
    --lr 3.9e-6
    --min-lr 3.9e-7
    --lr-decay-style cosine
    --lr-warmup-init 3.9e-7
    --lr-warmup-fraction 0.01
    --weight-decay 0.1
    --clip-grad 1.0
    --bf16
    --adam-beta1 0.9
    --adam-beta2 0.95
)

MODEL_PARALLEL_ARGS=(
    --tensor-model-parallel-size 1
    --pipeline-model-parallel-size 2
    --expert-model-parallel-size 8
    --expert-tensor-parallel-size 1
    --context-parallel-size 1
    --num-layers-per-virtual-pipeline-stage 2
    --use-distributed-optimizer
    --sequence-parallel
    --overlap-param-gather
    --overlap-grad-reduce
)

LOGGING_ARGS=(
    --log-throughput
    --log-interval 1
    --log-memory-to-tensorboard
    --log-validation-ppl-to-tensorboard
    --logging-level 40
    --save-interval 10000
    --eval-interval 200
    --eval-iters -1
    #--save $CHECKPOINT_PATH \
    #--load $CHECKPOINT_PATH \
    --tensorboard-dir "${CHECKPOINT_PATH}/tensorboard"
    --no-load-optim
    --no-load-rng
    --no-save-optim
    --auto-detect-ckpt-format
    --dist-ckpt-strictness log_all
)

TORCH_PROFIE_ARGS=(
    --profile
    --profile-ranks 0
    --profile-step-start 3
    --profile-step-end 4
    --profile-dir torch_prof_deepseek671B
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
        --wandb-project ${WANDB_PROJECT:-"DeepseekV3"}
        --wandb-exp-name ${WANDB_NAME:-"DeepseekV3_671B"}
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
