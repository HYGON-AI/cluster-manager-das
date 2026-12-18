#!/usr/bin/env bash
# 【操作系统】使用当前环境中的 bash 解释执行本文件。

# 【操作系统】遇到命令失败(-e)、未定义变量(-u)或管道中任一命令失败(pipefail)时立即退出。
set -Eeuo pipefail

# 【用户配置】管理面 Kubernetes context；Workload CR 创建在这个集群中。
ADMIN_CONTEXT="${ADMIN_CONTEXT:-$(kubectl config current-context)}"
# 【用户配置】数据面 Kubernetes context；PyTorchJob 和 Pod 最终创建在这个集群中。
DATA_CONTEXT="${DATA_CONTEXT:-${ADMIN_CONTEXT}}"
# 【Primus-SaFE】Workload 是集群级 CR，因此名字应在整个管理面集群内唯一。
WORKLOAD_NAME="${WORKLOAD_NAME:-primus-safe-pytorch-demo}"
# 【Primus-SaFE】Workspace 是平台资源；Dispatcher 会把它作为数据面 namespace 使用。
WORKSPACE="${WORKSPACE:-default}"
# 【K8s 原生】容器镜像字段最终写入 Pod.spec.containers[].image；请替换为可访问的训练镜像。
IMAGE="${IMAGE:-docker.io/rocm/pytorch:latest}"
# 【业务程序】容器启动后执行的训练命令；示例只验证分布式 Pod 能否正常拉起。
TRAIN_COMMAND="${TRAIN_COMMAND:-python -c 'import os,time; print(os.environ); time.sleep(3600)'}"
# 【Primus-SaFE】PyTorchJob 第一组资源对应 Master；通常固定为 1 个副本。
MASTER_REPLICAS="${MASTER_REPLICAS:-1}"
# 【Primus-SaFE】PyTorchJob 第二组资源对应 Worker；这里默认创建 1 个 Worker。
WORKER_REPLICAS="${WORKER_REPLICAS:-1}"
# 【K8s 原生资源模型】每个 Master/Worker Pod 请求的 CPU 数量。
CPU_PER_POD="${CPU_PER_POD:-4}"
# 【K8s 扩展资源】每个 Master/Worker Pod 请求的 GPU 卡数，Dispatcher 会转换为 hygon.com/hcu。
GPU_PER_POD="${GPU_PER_POD:-1}"
# 【K8s 原生资源模型】每个 Pod 请求的内存。
MEMORY_PER_POD="${MEMORY_PER_POD:-16Gi}"
# 【K8s 原生资源模型】每个 Pod 请求的临时磁盘空间。
EPHEMERAL_STORAGE_PER_POD="${EPHEMERAL_STORAGE_PER_POD:-20Gi}"
# 【Primus-SaFE】整个 Workload 失败后的最大重新分发次数；不是容器 restartCount。
MAX_RETRY="${MAX_RETRY:-3}"
# 【Primus-SaFE】平台任务优先级；SaFE Scheduler 排队时会使用该值。
PRIORITY="${PRIORITY:-0}"

# 【操作系统】确认 kubectl 已安装，否则无法访问 Kubernetes API Server。
command -v kubectl >/dev/null 2>&1 || { echo "ERROR: kubectl not found" >&2; exit 1; }
# 【操作系统】确认 base64 已安装；Workload.entryPoints 使用 Base64 保存启动命令。
command -v base64 >/dev/null 2>&1 || { echo "ERROR: base64 not found" >&2; exit 1; }

# 【K8s 原生】验证管理面 context 存在，避免把 Workload 提交到错误集群。
kubectl config get-contexts "${ADMIN_CONTEXT}" --no-headers >/dev/null
# 【K8s 原生】验证数据面 context 存在，后续用它查询 PyTorchJob 和 Pod。
kubectl config get-contexts "${DATA_CONTEXT}" --no-headers >/dev/null

# 【Primus-SaFE】确认管理面已经安装 workloads.hygon.com CRD。
kubectl --context "${ADMIN_CONTEXT}" get crd workloads.hygon.com >/dev/null
# 【Primus-SaFE】确认用户指定的 Workspace 已经存在。
kubectl --context "${ADMIN_CONTEXT}" get workspaces.hygon.com "${WORKSPACE}" >/dev/null
# 【Kubeflow】确认数据面安装了 PyTorchJob CRD及对应 Training Operator。
kubectl --context "${DATA_CONTEXT}" get crd pytorchjobs.kubeflow.org >/dev/null
# 【K8s 原生】确认数据面存在与 Workspace 同名的 namespace。
kubectl --context "${DATA_CONTEXT}" get namespace "${WORKSPACE}" >/dev/null

# 【操作系统】把训练命令编码为单行 Base64；tr 去掉不同系统产生的换行符。
ENTRYPOINT_B64="$(printf '%s' "${TRAIN_COMMAND}" | base64 | tr -d '\r\n')"

# 【说明】打印本次提交目标，便于在执行前确认 context、Workspace 和资源规模。
printf 'Submitting Workload %s to admin context %s\n' "${WORKLOAD_NAME}" "${ADMIN_CONTEXT}"
# 【说明】打印数据面目标；生成的 PyTorchJob 将位于该 context 的 Workspace namespace。
printf 'Data plane: context=%s namespace=%s\n' "${DATA_CONTEXT}" "${WORKSPACE}"

# 【K8s 原生操作方式】kubectl apply 将下方 YAML 发送给管理面 kube-apiserver。
kubectl --context "${ADMIN_CONTEXT}" apply -f - <<EOF
# 【Primus-SaFE】hygon.com/v1 是平台安装的自定义 API，不是 Kubernetes 原生 API。
apiVersion: hygon.com/v1
# 【Primus-SaFE】Workload 是 SaFE 的统一任务抽象，不是真正运行容器的 Pod。
kind: Workload
# 【K8s 原生字段】所有 Kubernetes 对象和 CR 都使用 metadata 保存名称、标签等元数据。
metadata:
  # 【Primus-SaFE】Workload 为 cluster-scoped，所以这里不填写 metadata.namespace。
  name: ${WORKLOAD_NAME}
  # 【K8s 原生机制】自定义标签可用于查询；下面的值只是本脚本的示例标识。
  labels:
    example: primus-safe-pytorch-submit
# 【Primus-SaFE】spec 描述用户期望的任务类型、资源、镜像和重试策略。
spec:
  # 【Primus-SaFE】指定任务所属 Workspace；它不是 metadata.namespace。
  workspace: ${WORKSPACE}
  # 【Primus-SaFE】告诉 Dispatcher 应把本 Workload 转换成哪一种数据面对象。
  groupVersionKind:
    # 【Primus-SaFE】当前 Workload webhook 会根据 Kind 选择对应 ResourceTemplate。
    kind: PyTorchJob
    # 【Primus-SaFE/Kubeflow】本工程当前对接的是 kubeflow.org/v1 PyTorchJob 模板。
    version: v1
  # 【Primus-SaFE】PyTorchJob 的数组顺序为 Master、Worker，Dispatcher 按 ResourceTemplate 映射。
  resources:
    # 【Primus-SaFE】第 0 项描述 PyTorchJob Master 角色。
    - replica: ${MASTER_REPLICAS}
      # 【K8s 原生资源】最终写到 Master Pod 的 CPU requests/limits。
      cpu: "${CPU_PER_POD}"
      # 【K8s 扩展资源】最终写到 Master Pod 的 hygon.com/hcu requests/limits。
      gpu: "${GPU_PER_POD}"
      # 【K8s 原生资源】最终写到 Master Pod 的 memory requests/limits。
      memory: "${MEMORY_PER_POD}"
      # 【K8s 原生资源】最终写到 Master Pod 的 ephemeral-storage requests/limits。
      ephemeralStorage: "${EPHEMERAL_STORAGE_PER_POD}"
    # 【Primus-SaFE】第 1 项描述 PyTorchJob Worker 角色。
    - replica: ${WORKER_REPLICAS}
      # 【K8s 原生资源】最终写到每个 Worker Pod 的 CPU requests/limits。
      cpu: "${CPU_PER_POD}"
      # 【K8s 扩展资源】最终写到每个 Worker Pod 的 hygon.com/hcu requests/limits。
      gpu: "${GPU_PER_POD}"
      # 【K8s 原生资源】最终写到每个 Worker Pod 的 memory requests/limits。
      memory: "${MEMORY_PER_POD}"
      # 【K8s 原生资源】最终写到每个 Worker Pod 的 ephemeral-storage requests/limits。
      ephemeralStorage: "${EPHEMERAL_STORAGE_PER_POD}"
  # 【Primus-SaFE】images 与 resources 一一对应：第 0 项 Master，第 1 项 Worker。
  images:
    # 【K8s 原生语义】最终成为 Master Pod 容器镜像。
    - "${IMAGE}"
    # 【K8s 原生语义】最终成为 Worker Pod 容器镜像。
    - "${IMAGE}"
  # 【Primus-SaFE】entryPoints 同样与 resources 一一对应，并以 Base64 形式保存。
  entryPoints:
    # 【业务程序】Master 容器启动命令。
    - "${ENTRYPOINT_B64}"
    # 【业务程序】Worker 容器启动命令；实际训练时可改成另一条命令。
    - "${ENTRYPOINT_B64}"
  # 【Primus-SaFE】SaFE Scheduler 的平台层优先级，不等同于 Pod PriorityClassName。
  priority: ${PRIORITY}
  # 【Primus-SaFE】故障后允许 Failover 删除并重新分发任务的最大次数。
  maxRetry: ${MAX_RETRY}
  # 【Primus-SaFE】任务完成后保留 Workload 的秒数；TTL Controller 后续负责回收。
  ttlSecondsAfterFinished: 600
  # 【Primus-SaFE】控制是否忽略节点污点；false 表示故障节点的 NoSchedule 污点会生效。
  isTolerateAll: false
  # 【Primus-SaFE】环境变量最终由 Dispatcher 写入 Master 和 Worker 的 PodTemplate。
  env:
    # 【RCCL/业务环境变量】开启集合通信日志，便于定位多机多卡问题。
    NCCL_DEBUG: INFO
EOF

# 【Primus-SaFE】查询管理面 Workload；可观察 Pending、Running、Failed、Succeeded 等 Phase。
kubectl --context "${ADMIN_CONTEXT}" get workloads.hygon.com "${WORKLOAD_NAME}" -o wide

# 【说明】打印后续排障命令；Dispatcher 和 Operator 是异步控制器，对象不会瞬间全部出现。
printf '\nUseful follow-up commands:\n'
# 【Primus-SaFE】持续观察管理面 Workload 状态及 Conditions。
printf '  kubectl --context %q get workloads.hygon.com %q -w\n' "${ADMIN_CONTEXT}" "${WORKLOAD_NAME}"
# 【Kubeflow】查看 Dispatcher 在数据面生成的 PyTorchJob。
printf '  kubectl --context %q -n %q get pytorchjobs.kubeflow.org %q -o yaml\n' "${DATA_CONTEXT}" "${WORKSPACE}" "${WORKLOAD_NAME}"
# 【K8s 原生】按 SaFE 注入的 workload-id 标签查看最终实际运行的 Pod。
printf '  kubectl --context %q -n %q get pods -l primus-safe.workload.id=%q -o wide -w\n' "${DATA_CONTEXT}" "${WORKSPACE}" "${WORKLOAD_NAME}"
# 【K8s 原生】查看 Pod 调度失败、镜像拉取失败和容器退出等事件。
printf '  kubectl --context %q -n %q get events --sort-by=.lastTimestamp\n' "${DATA_CONTEXT}" "${WORKSPACE}"
# 【Primus-SaFE】删除管理面 Workload；finalizer 和控制器会继续清理数据面对象。
printf '  kubectl --context %q delete workloads.hygon.com %q\n' "${ADMIN_CONTEXT}" "${WORKLOAD_NAME}"
