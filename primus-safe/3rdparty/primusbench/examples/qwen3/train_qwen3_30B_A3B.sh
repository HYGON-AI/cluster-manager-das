#!/usr/bin/env bash
set -euo pipefail
# PRIMUSBENCH_FIXED_TORCHRUN_V1
: "${profiling:=}"
: "${launch_with_binding:=}"
: "${WANDB_API_KEY:=}"
: "${WANDB_PROJECT:=}"
: "${WANDB_NAME:=}"
INITIALIZATION_ARGS=( --num-workers 2)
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
    elif [[ $para == --reproduce* ]];then
        INITIALIZATION_ARGS=( --reproduce --num-workers 0)
        export MIOPEN_DEBUG_CONVOLUTION_DETERMINISTIC=1  # miopen 确定算法打开
        export ROCBLAS_ATOMICS_MOD=0                     # rocblas 关闭原子操作
        # 关闭miopen中的atomic操作算法, 只保留gemm算法
        export MIOPEN_DEBUG_CONV_FFT=0
        export MIOPEN_DEBUG_CONV_DIRECT=0
        export MIOPEN_DEBUG_CONV_GEMM=1
        export MIOPEN_DEBUG_CONV_WINOGRAD=0
        export MIOPEN_DEBUG_CONV_IMPLICIT_GEMM=0
    fi
done

# data path
# DATA_PATH=${DATASET_PATH:?"DATASET_PATH is required"}
# TOKENIZER_MODEL_PATH=${TOKENIZER_PATH:?"TOKENIZER_PATH is required"}
# CHECKPOINT_PATH=${CHECKPOINT_PATH:?"CHECKPOINT_PATH is required"}

DATA_PATH="/path/to/datasets/redpajama_text_document"                                                             # path to oscar-1GB_head-llama2_text_document
TOKENIZER_MODEL_PATH="/path/to/model/models/qwen3/qwen3-30b-a3b"                                                  # HuggingFace path to model. example Qwen/Qwen3-32B
CHECKPOINT_PATH="${MEGATRON_SRC:-/path/to/code/bench_check/Megatron-LM-das}/examples/qwen3"                                                       # path to ckpt


# default env
# Fixed-membership torchrun inputs supplied by PrimusBench.
: "${NNODES:?NNODES is required}"
: "${NODE_RANK:?NODE_RANK is required}"
: "${MASTER_ADDR:?MASTER_ADDR is required}"
: "${MASTER_PORT:?MASTER_PORT is required}"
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
MEGATRON_PATH="${MEGATRON_PATH:-${MEGATRON_SRC:-$(cd "${CURRENT_DIR}/../../.." && pwd)/Megatron-LM-das}}"
source "${MEGATRON_PATH}/requirements/env.sh"
export GLOG_minloglevel=3
export CUDA_DEVICE_MAX_CONNECTIONS=1
export HSA_FORCE_FINE_GRAIN_PCIE=1
export OMP_NUM_THREADS=1
export GPU_MAX_HW_QUEUES=10
export PYTHONPATH=${MEGATRON_PATH}/Megatron-LM:$PYTHONPATH
export PYTHONPATH=${MEGATRON_PATH}/Megatron-Bridge/src:$PYTHONPATH


export NVTE_USE_HIPBLASLT_GROUPEDGEMM=1
export TRITON_HOME=/tmp

DISTRIBUTED_ARGS=(
)

GPT_MODEL_ARGS=(
    --seq-length 4096
    --num-layers 48
    --hidden-size 2048
    --ffn-hidden-size 6144 
    --moe-ffn-hidden-size 768
    --num-attention-heads 32
    --max-position-embeddings 40960
    --num-query-groups 4
    --group-query-attention
    --normalization RMSNorm
    --position-embedding-type rope
    --untie-embeddings-and-output-weights
    --kv-channels 128

    --use-bridge
    --bridge-hf-model ${TOKENIZER_MODEL_PATH}
    # --load-weights
)

TRAINING_ARGS=(
    --transformer-impl transformer_engine
    --use-mcore-models 
    --micro-batch-size 1
    --global-batch-size 64
    --train-iters ${MODEL_TRAIN_ITERS:-20}
    --weight-decay 0.1 
    --adam-beta1 0.9 
    --adam-beta2 0.95 
    --init-method-std 0.006 
    --clip-grad 1.0 
    --bf16
    --disable-bias-linear
    --attention-dropout 0
    --hidden-dropout 0
    --swiglu
    --qk-layernorm
    --rotary-base 10000000
    --lr 1.0e-6 
    --lr-decay-style cosine 
    --min-lr 1.0e-8
    --lr-warmup-iters 1
    --ckpt-format torch
    --ddp-average-in-collective
    --overlap-grad-reduce
    --overlap-param-gather
)

MOE_ARGS=(
    --num-experts 128
    --moe-router-topk 8
    --moe-router-load-balancing-type aux_loss
    --moe-aux-loss-coeff 1e-3
    --moe-token-dispatcher-type alltoall
    --moe-permute-fusion
    --moe-grouped-gemm
    --moe-router-fusion
    --moe-router-force-load-balancing
)

MODEL_PARALLEL_ARGS=(
    --tensor-model-parallel-size 1
    --pipeline-model-parallel-size 2
    --expert-model-parallel-size 8
    --expert-tensor-parallel-size 1
    --context-parallel-size 1
    --use-distributed-optimizer 
    --sequence-parallel
)

DATA_ARGS=(
    --tokenizer-type HuggingFaceTokenizer
    --tokenizer-model ${TOKENIZER_MODEL_PATH}
    --data-path ${DATA_PATH} 
    --split 949,50,1
)

EVAL_AND_LOGGING_ARGS=(
    --log-throughput
    --eval-iters 5
    --log-interval 1
    --save-interval 1000 
    --eval-interval 1000 
    # --save $CHECKPOINT_PATH
    # --load $CHECKPOINT_PATH
    --tensorboard-dir "${CHECKPOINT_PATH}/tensorboard" 
)

TORCH_PROFIE_ARGS=(
    --profile
    --profile-ranks 0
    --profile-step-start 5
    --profile-step-end 6
    --profile-dir torch_prof_qwen3_30B_A3B_tp1-pp1-ep8-etp1-cp1_pretrain
    --use-pytorch-profiler
    --pytorch-profiler-collect-callstack
)

HIP_PROFIE_ARGS=(
    --profile
    --profile-ranks 0 5
    --profile-step-start 4
    --profile-step-end 5
    --use-hip-profiler
)

APP="python -u ${MEGATRON_PATH}/pretrain_gpt.py \
    ${GPT_MODEL_ARGS[@]} \
    ${MOE_ARGS[@]} \
    ${TRAINING_ARGS[@]} \
    ${MODEL_PARALLEL_ARGS[@]} \
    ${DATA_ARGS[@]} \
    ${EVAL_AND_LOGGING_ARGS[@]} \
    ${DISTRIBUTED_ARGS[@]} \
    ${INITIALIZATION_ARGS[@]} \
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
