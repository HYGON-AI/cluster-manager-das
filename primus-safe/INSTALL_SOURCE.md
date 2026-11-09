# Primus-SaFE 首次安装：逐步执行手册

适用于已具备 Kubernetes、Hygon 设备驱动和共享存储的环境。将源码与镜像包复制到现场后，按本手册各节依次执行，可完成与当前 `SaFE/bootstrap/install.sh` 相同的平台安装与验收，并注册页面部署模板。

**脚本镜像处理为可选项**：直接运行 `install.sh` 时，`IMAGE_ARCHIVE_DIR` 默认留空，不检查镜像目录、Operator 镜像包或节点镜像缓存，也不加载镜像，直接使用节点已有镜像。只有填写该参数，才检查目录和各目标节点的镜像，并按需加载镜像包；此时目录不存在或不可读仍会报错。`IMAGE_ARCHIVES` 和独立 Operator 归档参数仅在目录非空时生效。

```bash
# 节点镜像已准备好：跳过镜像检查和加载
bash /path/to/code/primus-safe/SaFE/bootstrap/install.sh

# 需要检查并按需导入离线镜像：显式指定共享目录
IMAGE_ARCHIVE_DIR=/path/to/image-staging \
bash /path/to/code/primus-safe/SaFE/bootstrap/install.sh
```

下文逐步手动安装流程仍显式配置镜像目录并执行镜像验收；上述可选行为适用于脚本入口。

安装可选择以下两种方式：

- **直接使用安装脚本**：准备好环境、源码和镜像，并按现场情况配置安装参数后，执行：

  ```bash
  bash /path/to/code/primus-safe/SaFE/bootstrap/install.sh
  ```

- **逐步手动安装**：按照下文各节，从填写现场参数开始，依次执行安装与验收命令。

**选择逐步安装时，所有命令在安装机的同一个 Bash 会话中按顺序执行。任何命令失败，先处理原因，再继续下一节。** 下文直接列出安装命令，不需要先定义安装函数，也不需要 source 或执行 `install.sh`。`${K[@]}`、`${H[@]}` 分别是固定 Kubernetes context 的 kubectl、Helm 命令数组。

源码内的 `install-images.py`、`install-operators.py`、`install-manifests.py`、`install-opensearch.py` 和 `install-database.py` 是随项目交付的辅助程序，用于镜像核对、清单渲染、OpenSearch 交接和数据库验收；本文直接展示如何调用它们。

本流程不安装 Kubernetes、不重配存储或主机驱动、不从历史备份恢复数据库和密钥。已有健康的训练控制器和已 deployed 的平台 Release 复用；发现半安装或 pending 状态时先处理，不强行接管。默认不重新安装设备插件，也不自动部署 node-agent、training-analysis、training-notification。

历史交付包 `/path/to/image-staging/primus-safe-hcu-remediation-20261102-v1.tar.gz` 包含 2026-11-02 的六个整改镜像，不包含本次新镜像。此前的镜像 ID 和验证记录保存在 `/path/to/code/job_record/hcu-migration-20261102/`。历史章节中的标签仅对应当次交付，当前默认值以本节说明及第 1 节参数区为准。

本手册主体用于首次安装。`install.sh` 复用已部署的 Helm Release，不会因为默认镜像变化就自动升级已有 Release；已有集群按第 19 节升级。


**2026-11-09 更新：** `APISERVER_IMAGE`、`WEB_IMAGE`、`AGENT_IMAGE` 默认使用 `naming-validation-20261109-v1`，分别对应 API Server、Web 和 node-agent。其他组件沿用 `install.sh` 中的原有默认版本；Job Manager 和 training-analysis 仍为 `ray-analysis-recovery-20261106-v1`，本次未切换现有演示环境。新镜像包、改名清单和验证结果见第 30 节。实际 PyTorchJob、RayJob、PrimusBench 任务由用户安装后验证，目前不能据此认定完整训练流程已通过。

## 安装前：下载源码与子模块

本仓库通过 Git 子模块引用以下项目：

| 本地路径 | 下载地址 | 跟踪分支 | 本次固定提交 |
| --- | --- | --- | --- |
| `3rdparty/Megatron-LM-das` | [HYGON-AI/Megatron-LM-das](https://github.com/HYGON-AI/Megatron-LM-das) | `core_v0.18.2` | `52b4450c3ea3031615aa1e324334c5268a2ee6a7` |
| `3rdparty/train-cookbook-das` | [HYGON-AI/train-cookbook-das](https://github.com/HYGON-AI/train-cookbook-das) | 默认分支 `main` | `1559d27dd701b62f59383321e2a68257769724ee` |

首次下载时，把 `<primus-safe-url>` 换成实际使用的 primus-safe 仓库地址：

```bash
git clone --recurse-submodules <primus-safe-url> primus-safe
cd primus-safe
```

已经下载 primus-safe 的用户，在仓库根目录执行：

```bash
git submodule sync --recursive
git submodule update --init --recursive -- 3rdparty/Megatron-LM-das 3rdparty/train-cookbook-das
```

普通 `update --init` 下载 primus-safe 记录的提交，不会自动追踪最新代码。需要主动更新训练手册到 `main` 最新提交时，先确认该目录没有本地修改，再执行：

```bash
git submodule update --remote -- 3rdparty/train-cookbook-das
```

更新后，主仓库的子模块指针会变化；由维护者将新指针提交到 primus-safe，其他用户才会下载到这一版本。下载和初始化不需要向两个子模块仓库提交代码。

如果这两个目录已经有现场修改，先检查 `git -C <目录> status` 并备份，避免直接使用 `--force` 覆盖。未提交到子模块上游的现场修改不会随子模块下载分发。

如本次安装直接使用这两个子模块，第 1 节及 `SaFE/bootstrap/install.sh` 中的 `MEGATRON_SRC`、`COOKBOOK_SRC` 分别填写 `$SRC/3rdparty/Megatron-LM-das`、`$SRC/3rdparty/train-cookbook-das`。`PRIMUSBENCH_SRC` 单独配置；现有 `bench_check` 目录及已部署服务不会因新增子模块声明而自动切换。

## 1. 填写现场参数

当前 `hostfile` 选择 `m09r2n09`。先确认目标节点没有磁盘压力；真实 8 卡训练及硬件探针需要确认显卡测试窗口，不能把 Kubernetes 的可分配数量当成物理显卡空闲的证明。

先修改路径、节点文件、入口 IP、StorageClass 和镜像标签。下面按当前 `3rdparty` 交付布局填写；若源码分开存放，只改相应变量。`MEGATRON_SRC` 指向训练代码，`COOKBOOK_SRC` 指向训练手册，`PRIMUSBENCH_SRC` 指向基准工具；三个目录独立配置。`MODEL_CODE` 仅作为旧环境变量别名。

```bash
set -euo pipefail
umask 077
export PYTHONDONTWRITEBYTECODE=1
SRC=${SRC:-/path/to/code/primus-safe}
ROBUST_SRC=${ROBUST_SRC:-$SRC/3rdparty/primus-robust}
ANALYSIS_SRC=${ANALYSIS_SRC:-$SRC/3rdparty/training-analysis}
NOTIFICATION_SRC=${NOTIFICATION_SRC:-$SRC/3rdparty/training-notification}
BENCH_CHECK_ROOT=${BENCH_CHECK_ROOT:-/path/to/code/bench_check}
MEGATRON_SRC=${MEGATRON_SRC:-${MODEL_CODE:-$BENCH_CHECK_ROOT/Megatron-LM-das}}
MODEL_CODE=$MEGATRON_SRC
COOKBOOK_SRC=${COOKBOOK_SRC:-$BENCH_CHECK_ROOT/train-cookbook-das}
PRIMUSBENCH_SRC=${PRIMUSBENCH_SRC:-$BENCH_CHECK_ROOT/primusbench}
PRIMUSBENCH_CATALOG=${PRIMUSBENCH_CATALOG:-$PRIMUSBENCH_SRC/generated/model_cases.json}
SHARED_ROOT=${SHARED_ROOT:-/path/to}
IMAGE_ARCHIVE_DIR=${IMAGE_ARCHIVE_DIR:-/path/to/image-staging}
NODE_FILE=${NODE_FILE:-/path/to/code/primus-safe/hostfile}

TRAINING_OPERATOR_SRC=${TRAINING_OPERATOR_SRC:-$SRC/3rdparty/training-operator}
TRAINING_OPERATOR_OVERLAY=${TRAINING_OPERATOR_OVERLAY:-$TRAINING_OPERATOR_SRC/manifests/overlays/standalone}
TRAINING_OPERATOR_IMAGE=${TRAINING_OPERATOR_IMAGE:-ghcr.io/kubeflow/training-v1/training-operator:v1-3f15cb8}
TRAINING_OPERATOR_IMAGE_ARCHIVE=${TRAINING_OPERATOR_IMAGE_ARCHIVE-$TRAINING_OPERATOR_SRC/training-operator-v1.9.2-image.tar}
TRAINING_OPERATOR_NAMESPACE=${TRAINING_OPERATOR_NAMESPACE:-kubeflow}
TRAINING_OPERATOR_DEPLOYMENT=${TRAINING_OPERATOR_DEPLOYMENT:-training-operator}
KUBERAY_CHART=${KUBERAY_CHART:-$SRC/SaFE/charts/kuberay-operator-1.4.2.tgz}
KUBERAY_IMAGE=${KUBERAY_IMAGE:-primus-safe/kuberay-operator:v1.4.2-head-recovery-20261030-v1}
KUBERAY_IMAGE_ARCHIVE=${KUBERAY_IMAGE_ARCHIVE-$IMAGE_ARCHIVE_DIR/kuberay-operator-v1.4.2-head-recovery-20261030-v1.tar}
KUBERAY_NAMESPACE=${KUBERAY_NAMESPACE:-ray-system}
KUBERAY_RELEASE=${KUBERAY_RELEASE:-kuberay-operator}
KUBERAY_DEPLOYMENT=${KUBERAY_DEPLOYMENT:-kuberay-operator}
KUBERAY_CPU=${KUBERAY_CPU:-1000m}
KUBERAY_MEMORY=${KUBERAY_MEMORY:-4Gi}
OPERATOR_WAIT_SECONDS=${OPERATOR_WAIT_SECONDS:-600}
PUBLIC_IP=${PUBLIC_IP:-10.211.9.29}
STORAGE_CLASS=${STORAGE_CLASS:-managed-nfs-storage}
CLUSTER_ID=${CLUSTER_ID:-k8s}
RESULTS_DIR=${RESULTS_DIR:-${SHARED_ROOT:+$SHARED_ROOT/primusbench-results}}
AGENT_RUNTIME_ROOT=${AGENT_RUNTIME_ROOT:-${SHARED_ROOT:+$SHARED_ROOT/node-agent}}

SSH_USER=${SSH_USER:-${USER:-}}
SSH_PORT=${SSH_PORT:-22}
SSH_IDENTITY_FILE=${SSH_IDENTITY_FILE:-}
SSH_BATCH_MODE=${SSH_BATCH_MODE:-no}
NODE_SSH_HOSTS=${NODE_SSH_HOSTS:-}
CRI_ENDPOINT=${CRI_ENDPOINT:-}
DOCKER_BIN=${DOCKER_BIN:-docker}
CTR_BIN=${CTR_BIN:-ctr}
CRICTL_BIN=${CRICTL_BIN:-crictl}
IMAGE_ARCHIVES=()
APISERVER_IMAGE=${APISERVER_IMAGE:-primus-safe/apiserver:naming-validation-20261109-v1}
RESOURCE_MANAGER_IMAGE=${RESOURCE_MANAGER_IMAGE:-primus-safe/resource-manager:model-hcu-20261103-v1}
JOB_MANAGER_IMAGE=${JOB_MANAGER_IMAGE:-primus-safe/job-manager:ray-analysis-recovery-20261106-v1}
WEBHOOKS_IMAGE=${WEBHOOKS_IMAGE:-primus-safe/webhooks:hcu-20261030-v1}
WEB_IMAGE=${WEB_IMAGE:-primus-safe/safe-web:naming-validation-20261109-v1}
ADDON_RUNNER_IMAGE=${ADDON_RUNNER_IMAGE:-primus-safe/addon-runner:sha256-6a7b33f62f4c}
AGENT_IMAGE=${AGENT_IMAGE:-primus-safe/node-agent:naming-validation-20261109-v1}
ANALYSIS_IMAGE=${ANALYSIS_IMAGE:-training-analysis:ray-analysis-recovery-20261106-v1}
NOTIFICATION_IMAGE=${NOTIFICATION_IMAGE:-primus-safe/training-notification:analysis-pending-20261105-v1}
PRIMUSBENCH_MODEL_IMAGE=${PRIMUSBENCH_MODEL_IMAGE:-primus-safe/primusbench-model:py312-hcu-20261103-v1}
PRIMUSBENCH_IMAGE=${PRIMUSBENCH_IMAGE:-}
EXTRA_IMAGES=()
OPENSEARCH_WAIT_SECONDS=${OPENSEARCH_WAIT_SECONDS:-900}
OPENSEARCH_AUDIT_ROOT=${OPENSEARCH_AUDIT_ROOT:-$SHARED_ROOT/write}
ROBUST_DB_CLUSTER=${ROBUST_DB_CLUSTER:-robust-db}
ROBUST_DB_NAME=${ROBUST_DB_NAME:-robust}
ROBUST_DB_USER=${ROBUST_DB_USER:-robust}
OPENSEARCH_REPLICAS=${OPENSEARCH_REPLICAS:-auto}
SELECTOR=${SELECTOR:-primus-safe.install.cluster=$CLUSTER_ID}
CERT_MANAGER_CHART=${CERT_MANAGER_CHART:-jetstack/cert-manager}
INGRESS_CHART=${INGRESS_CHART:-ingress-nginx/ingress-nginx}
SCHEDULER_CHART=${SCHEDULER_CHART:-scheduler-plugins/scheduler-plugins}
INGRESS_IMAGE_REGISTRY=${INGRESS_IMAGE_REGISTRY:-42.228.13.241:5000}
INGRESS_IMAGE_NAME=${INGRESS_IMAGE_NAME:-kubernetes/ingress-nginx-controller}
INGRESS_IMAGE_TAG=${INGRESS_IMAGE_TAG:-v1.12.0}
SCHEDULER_IMAGE=${SCHEDULER_IMAGE:-primussafe/kube-scheduler:202509051543}
SCHEDULER_CONTROLLER_IMAGE=${SCHEDULER_CONTROLLER_IMAGE:-registry.k8s.io/scheduler-plugins/controller:v0.31.8}
SKIP_DEVICES=true
RENDERER="$SRC/SaFE/bootstrap/install-manifests.py"
IMAGE_HELPER="$SRC/SaFE/bootstrap/install-images.py"
OPERATOR_HELPER="$SRC/SaFE/bootstrap/install-operators.py"
OPENSEARCH_HELPER="$SRC/SaFE/bootstrap/install-opensearch.py"
DATABASE_HELPER="$SRC/SaFE/bootstrap/install-database.py"
CONTEXT=$(kubectl config current-context)
K=(kubectl --context "$CONTEXT")
H=(helm --kube-context "$CONTEXT")
CLUSTER_UID=$("${K[@]}" get namespace kube-system -o jsonpath='{.metadata.uid}')
SSH_ARGS=(-p "$SSH_PORT" -o "BatchMode=$SSH_BATCH_MODE")
[[ -z "$SSH_IDENTITY_FILE" ]] || SSH_ARGS+=(-i "$SSH_IDENTITY_FILE")
declare -A SSH_HOSTS NODE_RUNTIMES SELECTED_NODES
export SRC ROBUST_SRC ANALYSIS_SRC NOTIFICATION_SRC BENCH_CHECK_ROOT MEGATRON_SRC MODEL_CODE COOKBOOK_SRC PRIMUSBENCH_SRC PRIMUSBENCH_CATALOG
export TRAINING_OPERATOR_SRC TRAINING_OPERATOR_OVERLAY
```

镜像标签以本节变量为准，不从 `.tar` 文件名推断。若独立 Operator 镜像归档未单独交付，而镜像已经位于通用归档或节点缓存，将 `TRAINING_OPERATOR_IMAGE_ARCHIVE` / `KUBERAY_IMAGE_ARCHIVE` 明确设置为空。

当前脚本的部分源码默认路径仍在项目外。本手册导出上述源码路径后，在同一会话选择使用脚本时会沿用这些路径；不能仅复制 `3rdparty` 而不配置路径。节点文件一行一个 Kubernetes Node 名，只填写本次安装的节点。`AGENT_RUNTIME_ROOT` 必须是 `/public`、`/mnt` 或 `/srv` 下专用、以 `/node-agent` 结尾的绝对路径。

## 2. 检查工具、集群、源码和节点

安装账户需要 Kubernetes CRD、Namespace、ClusterRole 等权限，并能访问参与节点实际使用的容器运行时；不使用主机 sudo。StorageClass 和共享目录必须已经准备好。此节只有检查和变量计算。

```bash
for tool in kubectl helm jq openssl python3 curl ssh ssh-agent ssh-add sha256sum find sort base64; do
  command -v "$tool" >/dev/null
done
python3 -c 'import yaml'
[[ "$CLUSTER_ID" =~ ^[a-z0-9]([-a-z0-9]*[a-z0-9])?$ ]]
[[ "$SSH_USER" =~ ^[a-zA-Z_][a-zA-Z0-9_-]*$ ]]
[[ "$SSH_PORT" =~ ^[0-9]+$ ]] && ((SSH_PORT > 0 && SSH_PORT < 65536))
[[ "$SSH_BATCH_MODE" == yes || "$SSH_BATCH_MODE" == no ]]
[[ "$SELECTOR" =~ ^[a-zA-Z0-9./_-]+=[a-zA-Z0-9._-]+$ ]]
[[ "$OPENSEARCH_WAIT_SECONDS" =~ ^[1-9][0-9]*$ && "$OPERATOR_WAIT_SECONDS" =~ ^[1-9][0-9]*$ ]]
for name in "$TRAINING_OPERATOR_NAMESPACE" "$TRAINING_OPERATOR_DEPLOYMENT" "$KUBERAY_NAMESPACE" "$KUBERAY_DEPLOYMENT" "$KUBERAY_RELEASE"; do
  [[ ${#name} -le 63 && "$name" =~ ^[a-z0-9]([-a-z0-9]*[a-z0-9])?$ ]]
done
((${#KUBERAY_RELEASE} <= 53))
python3 "$DATABASE_HELPER" check-source
"${K[@]}" get nodes -o wide
"${K[@]}" get storageclass "$STORAGE_CLASS"
for resource in customresourcedefinitions.apiextensions.k8s.io clusterroles.rbac.authorization.k8s.io namespaces; do
  [[ "$("${K[@]}" auth can-i create "$resource" --all-namespaces)" == yes ]]
done
for path in "$SRC/SaFE/charts/primus-safe" "$SRC/SaFE/charts/primus-safe-cr" "$ROBUST_SRC/charts" \
  "$ANALYSIS_SRC/charts/training-analysis" "$NOTIFICATION_SRC/charts/training-notification" \
  "$SRC/SaFE/addons/catalog" "$SRC/SaFE/node-agent/charts/node-agent" "$PRIMUSBENCH_SRC"; do
  test -d "$path"
done
test -r "$MEGATRON_SRC/pretrain_gpt.py"
test -r "$MEGATRON_SRC/requirements/env.sh"
test -d "$COOKBOOK_SRC/docs/model-framework/megatron/BW1000"
PRIMUSBENCH_CATALOG_SHA256=$(python3 "$SRC/SaFE/bootstrap/install-primusbench.py" "$MEGATRON_SRC" "$COOKBOOK_SRC" "$PRIMUSBENCH_SRC" "$PRIMUSBENCH_CATALOG")
test -x "$RENDERER"
test -d "$IMAGE_ARCHIVE_DIR"
test -w "$SHARED_ROOT"
for path in "$SRC" "$ROBUST_SRC" "$ANALYSIS_SRC" "$NOTIFICATION_SRC" "$MODEL_CODE" \
  "$PRIMUSBENCH_SRC" "$SHARED_ROOT" "$IMAGE_ARCHIVE_DIR" "$RESULTS_DIR" "$AGENT_RUNTIME_ROOT"; do
  [[ "$path" == /* && "$path" != *[[:space:]]* && "$path" != *"'"* && "$path" != *','* && "$path" != *'\'* ]]
done
python3 - "$AGENT_RUNTIME_ROOT" <<'PY'
import os,sys
p=sys.argv[1]
assert os.path.normpath(p)==p and p.endswith('/node-agent') and p.startswith(('/public/','/mnt/','/srv/'))
PY
for path in "$RESULTS_DIR" "$AGENT_RUNTIME_ROOT/state" "$AGENT_RUNTIME_ROOT/journal"; do
  [[ ! -L "$path" ]]
  [[ ! -e "$path" || -d "$path" && -w "$path" ]]
done
node_names=$(python3 "$RENDERER" nodes-file "$NODE_FILE")
mapfile -t INSTALL_NODES <<< "$node_names"
((${#INSTALL_NODES[@]} > 0))
for node in "${INSTALL_NODES[@]}"; do
  SELECTED_NODES[$node]=1
  "${K[@]}" get node "$node" -o json | jq -e 'any(.status.conditions[]; .type=="Ready" and .status=="True")' >/dev/null
  SSH_HOSTS[$node]=$("${K[@]}" get node "$node" -o json | jq -er '[.status.addresses[]|select(.type=="InternalIP")|.address][0]')
  runtime=$("${K[@]}" get node "$node" -o jsonpath='{.status.nodeInfo.containerRuntimeVersion}')
  case "$runtime" in
    docker://*) NODE_RUNTIMES[$node]=docker ;;
    containerd://*) NODE_RUNTIMES[$node]=containerd; : "${CRI_ENDPOINT:?填写真实 containerd CRI endpoint}" ;;
    *) python3 -c 'import sys; sys.exit(sys.argv[1])' "不支持的运行时：$runtime" ;;
  esac
done
for mapping in $NODE_SSH_HOSTS; do
  node=${mapping%%=*}; host=${mapping#*=}
  [[ -n "${SSH_HOSTS[$node]:-}" && "$host" =~ ^[a-zA-Z0-9_.:-]+$ && "$host" != -* ]]
  SSH_HOSTS[$node]=$host
done
while IFS= read -r node; do
  [[ -n "${SELECTED_NODES[$node]:-}" ]]
done < <("${K[@]}" get nodes -l "$SELECTOR" -o json | jq -r '.items[].metadata.name')
  # 平台命名空间中出现不相关 Release 时停止，避免接管其他安装。
  "${H[@]}" list -A --all -o json | python3 -c '
import json,sys
allowed={"primus-safe":{"primus-safe","primus-safe-cr","primus-pgo","grafana-operator","training-analysis","node-agent","primus-safe-platform-addons"},"primus-robust":{"primus-robust"},"training-notification-system":{"training-notification"}}
for r in json.load(sys.stdin):
 if r["namespace"] in allowed and r["name"] not in allowed[r["namespace"]]:
  sys.exit("Unrelated Helm release in target namespace: "+r["namespace"]+"/"+r["name"])
'
export INSTALL_SELECTOR="$SELECTOR" INSTALL_RESULTS="$RESULTS_DIR"
INSTALL_OLD_RESULTS=$(python3 "$RENDERER" yaml-value "$SRC/SaFE/charts/primus-safe/values.yaml" primusbench.results.hostPath)
INSTALL_PGO_IMAGES=$(python3 "$RENDERER" yaml-value "$SRC/SaFE/charts/primus-pgo/values.yaml" relatedImages)
export INSTALL_OLD_RESULTS INSTALL_PGO_IMAGES
[[ -n "$PRIMUSBENCH_IMAGE" ]] || PRIMUSBENCH_IMAGE=$(python3 "$RENDERER" yaml-value "$SRC/SaFE/charts/primus-safe/values.yaml" primusbench.image)
if [[ "$OPENSEARCH_REPLICAS" == auto ]]; then
  OPENSEARCH_REPLICAS=${#INSTALL_NODES[@]}
  ((OPENSEARCH_REPLICAS <= 3)) || OPENSEARCH_REPLICAS=3
fi
[[ "$OPENSEARCH_REPLICAS" =~ ^[1-9][0-9]*$ ]] && ((OPENSEARCH_REPLICAS <= ${#INSTALL_NODES[@]}))
os_settings=$("${H[@]}" template primus-robust "$ROBUST_SRC" -n primus-robust \
  --set-string "global.storageClass=$STORAGE_CLASS" --show-only charts/logs/templates/opensearch.yaml |
  python3 "$RENDERER" opensearch-settings "$OPENSEARCH_REPLICAS")
OPENSEARCH_IMAGE=$(jq -er .image <<< "$os_settings")
OPENSEARCH_POOLS=$(jq -cer .pools <<< "$os_settings")
  canary_nodes=$(printf '%s\n' "${INSTALL_NODES[@]}" | python3 -c 'import json,sys; print(json.dumps(sys.stdin.read().splitlines()))')
  SAFE_HELM_ARGS=(
    --set-string "global.public_host=$PUBLIC_IP" --set-string "global.storage_class=$STORAGE_CLASS"
    --set-string "global.existing_cluster_name=$CLUSTER_ID"
    --set-string "apiserver.image=$APISERVER_IMAGE" --set-string "resource_manager.image=$RESOURCE_MANAGER_IMAGE"
    --set-string "job_manager.image=$JOB_MANAGER_IMAGE" --set-string "webhooks.image=$WEBHOOKS_IMAGE"
    --set-string "resource_manager.addon_runner_image=$ADDON_RUNNER_IMAGE" --set-string "web.image=$WEB_IMAGE"
    --set-json "resource_manager.addon_canary_nodes=$canary_nodes"
    --set-string "primusbench.image=$PRIMUSBENCH_IMAGE" --set-string "primusbench.modelImage=$PRIMUSBENCH_MODEL_IMAGE"
    --set-string "primusbench.modelCode.hostPath=$MEGATRON_SRC"
    --set-string "primusbench.source.hostPath=$PRIMUSBENCH_SRC" --set-string "primusbench.cookbook.hostPath=$COOKBOOK_SRC"
    --set-file "primusbench.catalogJSON=$PRIMUSBENCH_CATALOG" --set-string "primusbench.catalogSha256=$PRIMUSBENCH_CATALOG_SHA256"
    --set-string "primusbench.results.hostPath=$RESULTS_DIR"
    --set ssh.enable=true --set ssh.generate_secret=true
  )

  ROBUST_HELM_ARGS=(
    --set-string "global.storageClass=$STORAGE_CLASS" --set-string "global.clusterName=$CLUSTER_ID"
    --set-string "telemetry-gateway.alerts.clusterName=$CLUSTER_ID"
    --set-string "container-event-exporter.config.clusterName=$CLUSTER_ID"
    --set-string "log-alert-evaluator.config.clusterName=$CLUSTER_ID"
    --set-json "logs.opensearch.nodePools=$OPENSEARCH_POOLS"
  )
```

`OPENSEARCH_REPLICAS=auto` 取节点数与 3 的较小值，不能超过选定节点数；1/2 副本允许安装，但不具备 3 管理节点的故障容忍能力。修改目标 context 后应重新执行本节，不能继续复用旧会话变量。共享目录、代码和归档必须在所有选定节点以相同绝对路径可见。

## 3. 检查并准备 Training Operator、KubeRay

先检查现有控制器。健康则复用；不存在才渲染本地源码/Chart；不健康或半安装时停止。此节不创建控制器。

```bash
TRAINING_OPERATOR_PLAN=$(python3 "$OPERATOR_HELPER" inspect --context "$CONTEXT" --component training \
  --namespace "$TRAINING_OPERATOR_NAMESPACE" --deployment "$TRAINING_OPERATOR_DEPLOYMENT" --release training-operator)
KUBERAY_PLAN=$(python3 "$OPERATOR_HELPER" inspect --context "$CONTEXT" --component kuberay \
  --namespace "$KUBERAY_NAMESPACE" --deployment "$KUBERAY_DEPLOYMENT" --release "$KUBERAY_RELEASE")
for plan in "$TRAINING_OPERATOR_PLAN" "$KUBERAY_PLAN"; do
  printf '%s\n' "$plan" | jq .
  case "$(jq -r .state <<< "$plan")" in healthy|absent) ;; *) python3 -c 'import sys; sys.exit(sys.argv[1])' "控制器状态不完整，先处理再继续" ;; esac
done
TRAINING_OPERATOR_MANIFEST=""
KUBERAY_MANIFEST=""
if [[ "$(jq -r .state <<< "$TRAINING_OPERATOR_PLAN")" == absent ]]; then
  [[ "$TRAINING_OPERATOR_SRC" == /* && "$TRAINING_OPERATOR_OVERLAY" == /* ]]
  test -d "$TRAINING_OPERATOR_SRC"
  test -r "$TRAINING_OPERATOR_OVERLAY/kustomization.yaml"
  TRAINING_OPERATOR_MANIFEST=$(kubectl kustomize "$TRAINING_OPERATOR_OVERLAY" |
    python3 "$OPERATOR_HELPER" render-training --image "$TRAINING_OPERATOR_IMAGE" \
      --selector "$SELECTOR" --namespace "$TRAINING_OPERATOR_NAMESPACE" --deployment "$TRAINING_OPERATOR_DEPLOYMENT")
fi
  [[ "$KUBERAY_IMAGE" != *@* && "${KUBERAY_IMAGE##*/}" == *:* && -n "${KUBERAY_IMAGE##*:}" ]] || \
    python3 -c 'import sys; sys.exit(sys.argv[1])' 'KUBERAY_IMAGE must have an explicit tag; this 1.4.2 Chart constructs repository:tag.'
  KUBERAY_HELM_ARGS=(
    --create-namespace --version 1.4.2
    --set-string "image.repository=${KUBERAY_IMAGE%:*}" --set-string "image.tag=${KUBERAY_IMAGE##*:}"
    --set-string image.pullPolicy=IfNotPresent
    --set-string "fullnameOverride=$KUBERAY_DEPLOYMENT" --set-string "nameOverride=$KUBERAY_DEPLOYMENT"
    --set-string "componentOverride=$KUBERAY_DEPLOYMENT" --set-string "serviceAccount.name=$KUBERAY_DEPLOYMENT"
    --set-string 'env[0].name=ENABLE_INIT_CONTAINER_INJECTION' --set-string 'env[0].value=false'
    --set leaderElectionEnabled=true --set rbacEnable=true
    --set crNamespacedRbacEnable=true --set singleNamespaceInstall=false
    --set-string "resources.requests.cpu=$KUBERAY_CPU" --set-string "resources.limits.cpu=$KUBERAY_CPU"
    --set-string "resources.requests.memory=$KUBERAY_MEMORY" --set-string "resources.limits.memory=$KUBERAY_MEMORY"
  )

if [[ "$(jq -r .state <<< "$KUBERAY_PLAN")" == absent ]]; then
  test -r "$KUBERAY_CHART"
  "${H[@]}" show chart "$KUBERAY_CHART" | python3 -c 'import sys,yaml; d=yaml.safe_load(sys.stdin); assert d["name"]=="kuberay-operator" and str(d["version"])=="1.4.2"'
  KUBERAY_MANIFEST=$("${H[@]}" template "$KUBERAY_RELEASE" "$KUBERAY_CHART" -n "$KUBERAY_NAMESPACE" \
    "${KUBERAY_HELM_ARGS[@]}" --include-crds --post-renderer "$RENDERER")
  printf '%s\n' "$KUBERAY_MANIFEST" | python3 -c 'import sys,yaml
ns,name=sys.argv[1:]; ds=[d for d in yaml.safe_load_all(sys.stdin) if d]
controls=[d for d in ds if d.get("kind")=="Deployment"]
assert len(controls)==1 and controls[0]["metadata"]["name"]==name and controls[0]["metadata"].get("namespace",ns)==ns
assert {"rayjobs.ray.io","rayclusters.ray.io","rayservices.ray.io"}<={d["metadata"]["name"] for d in ds if d.get("kind")=="CustomResourceDefinition"}' "$KUBERAY_NAMESPACE" "$KUBERAY_DEPLOYMENT"
fi
```

Training Operator 使用 v1 standalone Overlay，不能改成 manifests/v2。KubeRay 固定本地 Chart 1.4.2；现有控制器检测还会校验 API、就绪状态和 Training Operator 的 Webhook。

## 4. 汇总镜像、核对共享路径并导入每个节点

先完成所有节点的检查，再开始任何节点的导入。相同标签且 image ID 相同会跳过；缺失或 ID 不同才加载。不能用安装机的 Docker 缓存代替其他节点的真实 CRI 缓存。

```bash
if ((${#IMAGE_ARCHIVES[@]} == 0)); then
  mapfile -d '' -t IMAGE_ARCHIVES < <(find "$IMAGE_ARCHIVE_DIR" -maxdepth 1 -type f \
    \( -name '*.tar' -o -name '*.tar.gz' -o -name '*.tgz' \) -print0 | sort -z)
fi
for component in training kuberay; do
  if [[ "$component" == training ]]; then plan=$TRAINING_OPERATOR_PLAN; archive=$TRAINING_OPERATOR_IMAGE_ARCHIVE
  else plan=$KUBERAY_PLAN; archive=$KUBERAY_IMAGE_ARCHIVE; fi
  if [[ "$(jq -r .state <<< "$plan")" == absent && -n "$archive" ]]; then
    test -r "$archive"
    [[ "$archive" == /* && "$archive" != *[[:space:]]* ]]
    found=false
    for existing in "${IMAGE_ARCHIVES[@]}"; do [[ "$existing" != "$archive" ]] || found=true; done
    [[ "$found" == true ]] || IMAGE_ARCHIVES+=("$archive")
  fi
done
IMAGE_PLAN=$(python3 "$IMAGE_HELPER" inventory "${IMAGE_ARCHIVES[@]}")
REQUIRED_IMAGES=("$APISERVER_IMAGE" "$RESOURCE_MANAGER_IMAGE" "$JOB_MANAGER_IMAGE" "$WEBHOOKS_IMAGE" "$WEB_IMAGE" "$ADDON_RUNNER_IMAGE" \
  "$AGENT_IMAGE" "$ANALYSIS_IMAGE" "$NOTIFICATION_IMAGE" "$PRIMUSBENCH_IMAGE" "$PRIMUSBENCH_MODEL_IMAGE" "$OPENSEARCH_IMAGE" "${EXTRA_IMAGES[@]}")
for manifest in "$TRAINING_OPERATOR_MANIFEST" "$KUBERAY_MANIFEST"; do
  [[ -n "$manifest" ]] || continue
  image_refs=$(printf '%s\n' "$manifest" | python3 "$RENDERER" images)
  [[ -z "$image_refs" ]] || { mapfile -t refs <<< "$image_refs"; REQUIRED_IMAGES+=("${refs[@]}"); }
done
if [[ "$SKIP_DEVICES" != true ]]; then
  image_refs=$(python3 "$RENDERER" images < "$ROBUST_SRC/deploy/hygon-devices.yaml")
  [[ -z "$image_refs" ]] || { mapfile -t refs <<< "$image_refs"; REQUIRED_IMAGES+=("${refs[@]}"); }
fi
for component in primus-safe primus-pgo grafana-operator primus-robust; do
  chart="$SRC/SaFE/charts/$component"; namespace=primus-safe; args=()
  case "$component" in
    primus-safe) args=("${SAFE_HELM_ARGS[@]}") ;;
    primus-robust) chart=$ROBUST_SRC; namespace=primus-robust; args=("${ROBUST_HELM_ARGS[@]}") ;;
  esac
  "${H[@]}" lint "$chart"
  rendered=$("${H[@]}" template "$component" "$chart" -n "$namespace" "${args[@]}" --include-crds --post-renderer "$RENDERER")
  image_refs=$(printf '%s\n' "$rendered" | python3 "$RENDERER" images)
  [[ -z "$image_refs" ]] || { mapfile -t refs <<< "$image_refs"; REQUIRED_IMAGES+=("${refs[@]}"); }
done
for node in "${INSTALL_NODES[@]}"; do
  printf -v remote_args '%q ' "${NODE_RUNTIMES[$node]}" "$CRI_ENDPOINT" "$DOCKER_BIN" "$CTR_BIN" "$CRICTL_BIN" \
    "$SRC" "$ROBUST_SRC" "$ANALYSIS_SRC" "$NOTIFICATION_SRC" "$MEGATRON_SRC" "$COOKBOOK_SRC" "$PRIMUSBENCH_SRC" "$PRIMUSBENCH_CATALOG" "$SHARED_ROOT" "${IMAGE_ARCHIVES[@]}"
  ssh "${SSH_ARGS[@]}" "$SSH_USER@${SSH_HOSTS[$node]}" "bash -s -- $remote_args" <<'REMOTE'
set -euo pipefail
runtime=$1; endpoint=$2; docker=$3; ctr=$4; crictl=$5; shift 5
command -v python3 >/dev/null
for path in "$@"; do test -r "$path"; done
if [[ "$runtime" == docker ]]; then
  options=$("$docker" info --format '{{json .SecurityOptions}}')
  [[ "$options" != *rootless* ]]
else
  test -n "$endpoint"
  "$ctr" --address "${endpoint#unix://}" --namespace k8s.io images list >/dev/null
  "$crictl" --runtime-endpoint "$endpoint" info >/dev/null
fi
REMOTE
done
for mode in check load; do
  for node in "${INSTALL_NODES[@]}"; do
    printf '\nImage %s: %s\n' "$mode" "$node"
    printf -v remote_args '%q ' python3 "$IMAGE_HELPER" "$mode" "$IMAGE_PLAN" "${NODE_RUNTIMES[$node]}" \
      "$CRI_ENDPOINT" "$DOCKER_BIN" "$CTR_BIN" "$CRICTL_BIN" "${REQUIRED_IMAGES[@]}"
    ssh "${SSH_ARGS[@]}" "$SSH_USER@${SSH_HOSTS[$node]}" "$remote_args"
  done
done
```

镜像归档目录应只放镜像包，不能混入源码压缩包。同一标签对应不同 image ID 的归档会被拒绝；先移出过时归档。空目录也允许，只要每个节点缓存已满足所有必需镜像。基础组件镜像也需事先交付；第 7 节在真正安装前再核对对应清单。

## 5. 标记本次安装节点

仅标记节点文件中的节点。此标签也会用于平台、数据实例和页面可选组件的调度。

```bash
[[ "$("${K[@]}" get namespace kube-system -o jsonpath='{.metadata.uid}')" == "$CLUSTER_UID" ]]
"${K[@]}" label node "${INSTALL_NODES[@]}" hygon.com/hcu=true "$SELECTOR" --overwrite
"${K[@]}" get nodes -l "$SELECTOR" -o wide
```

## 6. 首次创建训练命名空间、CRD 和控制器

每个代码块都会重新检查状态。首次安装显式创建命名空间并等待 Active，再安装 CRD，最后部署控制器。健康安装跳过；不完整安装停止。

### 6.1 Training Operator v1

```bash
namespace="$TRAINING_OPERATOR_NAMESPACE"; deployment="$TRAINING_OPERATOR_DEPLOYMENT"
plan=$(python3 "$OPERATOR_HELPER" inspect --context "$CONTEXT" --component training --namespace "$namespace" --deployment "$deployment" --release training-operator)
case "$(jq -r .state <<< "$plan")" in
  healthy) printf '%s\n' '复用健康控制器' ;;
  absent)
    old_plan="$TRAINING_OPERATOR_PLAN"; manifest="$TRAINING_OPERATOR_MANIFEST"
    [[ "$(jq -r .state <<< "$old_plan")" == absent && -n "$manifest" ]]
    "${K[@]}" create namespace "$namespace" --dry-run=client -o yaml | "${K[@]}" apply -f -
    "${K[@]}" wait "namespace/$namespace" --for=jsonpath='{.status.phase}'=Active --timeout=1m
    crds=$(printf '%s\n' "$manifest" | python3 -c 'import sys,yaml; ds=[d for d in yaml.safe_load_all(sys.stdin) if d and d.get("kind")=="CustomResourceDefinition"]; assert ds; yaml.safe_dump_all(ds,sys.stdout,sort_keys=False)')
    printf '%s\n' "$crds" | "${K[@]}" apply --server-side --field-manager=primus-safe-bootstrap-operators -f -
    while IFS= read -r name; do "${K[@]}" wait "crd/$name" --for=condition=Established --timeout=3m; done < <(printf '%s\n' "$crds" | python3 -c 'import sys,yaml; print("\n".join(d["metadata"]["name"] for d in yaml.safe_load_all(sys.stdin)))')
    printf '%s\n' "$manifest" | python3 -c 'import sys,yaml; yaml.safe_dump_all([d for d in yaml.safe_load_all(sys.stdin) if d and d.get("kind")!="CustomResourceDefinition"],sys.stdout,sort_keys=False)' |
    "${K[@]}" apply --server-side --field-manager=primus-safe-bootstrap-operators -f -
  "${K[@]}" wait --for=create "deployment/$TRAINING_OPERATOR_DEPLOYMENT" -n "$TRAINING_OPERATOR_NAMESPACE" --timeout=5m; "${K[@]}" rollout status "deployment/$TRAINING_OPERATOR_DEPLOYMENT" -n "$TRAINING_OPERATOR_NAMESPACE" --timeout=10m
    deadline=$((SECONDS + OPERATOR_WAIT_SECONDS))
    while true; do
      plan=$(python3 "$OPERATOR_HELPER" inspect --context "$CONTEXT" --component training --namespace "$namespace" --deployment "$deployment" --release training-operator)
      [[ "$(jq -r .state <<< "$plan")" != healthy ]] || break
      printf '%s\n' "$plan" | jq .
      ((SECONDS < deadline)) || { python3 -c 'import sys; sys.exit(sys.argv[1])' "控制器就绪检查超时"; }
      sleep 5
    done ;;
  *) printf '%s\n' "$plan" | jq .; python3 -c 'import sys; sys.exit(sys.argv[1])' "先处理现有控制器状态" ;;
esac
```

### 6.2 KubeRay 1.4.2

```bash
namespace="$KUBERAY_NAMESPACE"; deployment="$KUBERAY_DEPLOYMENT"
plan=$(python3 "$OPERATOR_HELPER" inspect --context "$CONTEXT" --component kuberay --namespace "$namespace" --deployment "$deployment" --release "$KUBERAY_RELEASE")
case "$(jq -r .state <<< "$plan")" in
  healthy) printf '%s\n' '复用健康控制器' ;;
  absent)
    old_plan="$KUBERAY_PLAN"; manifest="$KUBERAY_MANIFEST"
    [[ "$(jq -r .state <<< "$old_plan")" == absent && -n "$manifest" ]]
    "${K[@]}" create namespace "$namespace" --dry-run=client -o yaml | "${K[@]}" apply -f -
    "${K[@]}" wait "namespace/$namespace" --for=jsonpath='{.status.phase}'=Active --timeout=1m
    crds=$(printf '%s\n' "$manifest" | python3 -c 'import sys,yaml; ds=[d for d in yaml.safe_load_all(sys.stdin) if d and d.get("kind")=="CustomResourceDefinition"]; assert ds; yaml.safe_dump_all(ds,sys.stdout,sort_keys=False)')
    printf '%s\n' "$crds" | "${K[@]}" apply --server-side --field-manager=primus-safe-bootstrap-operators -f -
    while IFS= read -r name; do "${K[@]}" wait "crd/$name" --for=condition=Established --timeout=3m; done < <(printf '%s\n' "$crds" | python3 -c 'import sys,yaml; print("\n".join(d["metadata"]["name"] for d in yaml.safe_load_all(sys.stdin)))')
    "${H[@]}" install "$KUBERAY_RELEASE" "$KUBERAY_CHART" -n "$KUBERAY_NAMESPACE" \
    "${KUBERAY_HELM_ARGS[@]}" --post-renderer "$RENDERER" --wait --timeout "${OPERATOR_WAIT_SECONDS}s"
    deadline=$((SECONDS + OPERATOR_WAIT_SECONDS))
    while true; do
      plan=$(python3 "$OPERATOR_HELPER" inspect --context "$CONTEXT" --component kuberay --namespace "$namespace" --deployment "$deployment" --release "$KUBERAY_RELEASE")
      [[ "$(jq -r .state <<< "$plan")" != healthy ]] || break
      printf '%s\n' "$plan" | jq .
      ((SECONDS < deadline)) || { python3 -c 'import sys; sys.exit(sys.argv[1])' "控制器就绪检查超时"; }
      sleep 5
    done ;;
  *) printf '%s\n' "$plan" | jq .; python3 -c 'import sys; sys.exit(sys.argv[1])' "先处理现有控制器状态" ;;
esac
```

## 7. 安装或复用基础组件

已有 cert-manager、IngressClass nginx、第二调度器时复用。缺少时使用下列固定版本；离线环境将第 1 节的 Chart 变量改成本地交付路径。只复用现有集群，不安装或重配 Kubernetes。

```bash
if ! [[ -n "$("${K[@]}" get deployment cert-manager -n cert-manager --ignore-not-found -o name)" ]]; then
    if [[ "$CERT_MANAGER_CHART" == jetstack/* ]]; then
    "${H[@]}" repo add jetstack https://charts.jetstack.io --force-update
    "${H[@]}" repo update jetstack
    fi
release_status=$("${H[@]}" list -n cert-manager --all -o json | jq -r --arg n cert-manager '.[] | select(.name==$n) | .status')
case "$release_status" in
  deployed) printf '复用已有 Release：%s/%s\n' cert-manager cert-manager ;;
  pending-*) python3 -c 'import sys; sys.exit(sys.argv[1])' "Release cert-manager 仍有未完成的 Helm 操作，请先处理" ;;
  *)
    rendered=$("${H[@]}" template cert-manager "$CERT_MANAGER_CHART" -n cert-manager --create-namespace --version v1.17.2 \
      --set crds.enabled=true --set startupapicheck.enabled=false --post-renderer "$RENDERER" --include-crds)
    image_refs=$(printf '%s\n' "$rendered" | python3 "$RENDERER" images)
    refs=()
    [[ -z "$image_refs" ]] || mapfile -t refs <<< "$image_refs"
    for node in "${INSTALL_NODES[@]}"; do
      printf -v remote_args '%q ' "${NODE_RUNTIMES[$node]}" "$CRI_ENDPOINT" "$DOCKER_BIN" "$CRICTL_BIN" "${refs[@]}"
      ssh "${SSH_ARGS[@]}" "$SSH_USER@${SSH_HOSTS[$node]}" "bash -s -- $remote_args" <<'VERIFY_RELEASE_IMAGES'
set -euo pipefail
runtime=$1; endpoint=$2; docker=$3; crictl=$4; shift 4
for image in "$@"; do
  if [[ "$runtime" == docker ]]; then "$docker" image inspect "$image" >/dev/null
  else "$crictl" --runtime-endpoint "$endpoint" inspecti "$image" >/dev/null; fi
done
VERIFY_RELEASE_IMAGES
    done
    "${H[@]}" upgrade --install cert-manager "$CERT_MANAGER_CHART" -n cert-manager --create-namespace --version v1.17.2 \
      --set crds.enabled=true --set startupapicheck.enabled=false --post-renderer "$RENDERER" --wait --timeout 25m ;;
esac
  fi
  "${K[@]}" wait --for=create "deployment/cert-manager" -n cert-manager --timeout=5m; "${K[@]}" rollout status "deployment/cert-manager" -n cert-manager --timeout=10m
  "${K[@]}" wait --for=create "deployment/cert-manager-cainjector" -n cert-manager --timeout=5m; "${K[@]}" rollout status "deployment/cert-manager-cainjector" -n cert-manager --timeout=10m
  "${K[@]}" wait --for=create "deployment/cert-manager-webhook" -n cert-manager --timeout=5m; "${K[@]}" rollout status "deployment/cert-manager-webhook" -n cert-manager --timeout=10m
  if ! [[ -n "$("${K[@]}" get ingressclass nginx --ignore-not-found -o name)" ]]; then
    if [[ "$INGRESS_CHART" == ingress-nginx/* ]]; then
    "${H[@]}" repo add ingress-nginx https://kubernetes.github.io/ingress-nginx --force-update
    "${H[@]}" repo update ingress-nginx
    fi
release_status=$("${H[@]}" list -n ingress-nginx --all -o json | jq -r --arg n ingress-nginx '.[] | select(.name==$n) | .status')
case "$release_status" in
  deployed) printf '复用已有 Release：%s/%s\n' ingress-nginx ingress-nginx ;;
  pending-*) python3 -c 'import sys; sys.exit(sys.argv[1])' "Release ingress-nginx 仍有未完成的 Helm 操作，请先处理" ;;
  *)
    rendered=$("${H[@]}" template ingress-nginx "$INGRESS_CHART" -n ingress-nginx --create-namespace --version 4.12.0 \
      --set controller.kind=DaemonSet --set controller.hostNetwork=false \
      --set-string controller.image.registry="$INGRESS_IMAGE_REGISTRY" \
      --set-string controller.image.image="$INGRESS_IMAGE_NAME" \
      --set-string controller.image.tag="$INGRESS_IMAGE_TAG" --set-string controller.image.digest='' \
      --set controller.admissionWebhooks.enabled=false --set controller.service.type=NodePort \
      --set controller.service.nodePorts.http=31775 --set controller.service.externalTrafficPolicy=Cluster --post-renderer "$RENDERER" --include-crds)
    image_refs=$(printf '%s\n' "$rendered" | python3 "$RENDERER" images)
    refs=()
    [[ -z "$image_refs" ]] || mapfile -t refs <<< "$image_refs"
    for node in "${INSTALL_NODES[@]}"; do
      printf -v remote_args '%q ' "${NODE_RUNTIMES[$node]}" "$CRI_ENDPOINT" "$DOCKER_BIN" "$CRICTL_BIN" "${refs[@]}"
      ssh "${SSH_ARGS[@]}" "$SSH_USER@${SSH_HOSTS[$node]}" "bash -s -- $remote_args" <<'VERIFY_RELEASE_IMAGES'
set -euo pipefail
runtime=$1; endpoint=$2; docker=$3; crictl=$4; shift 4
for image in "$@"; do
  if [[ "$runtime" == docker ]]; then "$docker" image inspect "$image" >/dev/null
  else "$crictl" --runtime-endpoint "$endpoint" inspecti "$image" >/dev/null; fi
done
VERIFY_RELEASE_IMAGES
    done
    "${H[@]}" upgrade --install ingress-nginx "$INGRESS_CHART" -n ingress-nginx --create-namespace --version 4.12.0 \
      --set controller.kind=DaemonSet --set controller.hostNetwork=false \
      --set-string controller.image.registry="$INGRESS_IMAGE_REGISTRY" \
      --set-string controller.image.image="$INGRESS_IMAGE_NAME" \
      --set-string controller.image.tag="$INGRESS_IMAGE_TAG" --set-string controller.image.digest='' \
      --set controller.admissionWebhooks.enabled=false --set controller.service.type=NodePort \
      --set controller.service.nodePorts.http=31775 --set controller.service.externalTrafficPolicy=Cluster --post-renderer "$RENDERER" --wait --timeout 25m ;;
esac
  fi
  if ! [[ -n "$("${K[@]}" get deployment kube-scheduler-plugins -n kube-system --ignore-not-found -o name)" ]]; then
    if [[ "$SCHEDULER_CHART" == scheduler-plugins/* ]]; then
    "${H[@]}" repo add scheduler-plugins https://scheduler-plugins.sigs.k8s.io --force-update
    "${H[@]}" repo update scheduler-plugins
    fi
release_status=$("${H[@]}" list -n kube-system --all -o json | jq -r --arg n kube-scheduler-plugins '.[] | select(.name==$n) | .status')
case "$release_status" in
  deployed) printf '复用已有 Release：%s/%s\n' kube-system kube-scheduler-plugins ;;
  pending-*) python3 -c 'import sys; sys.exit(sys.argv[1])' "Release kube-scheduler-plugins 仍有未完成的 Helm 操作，请先处理" ;;
  *)
    rendered=$("${H[@]}" template kube-scheduler-plugins "$SCHEDULER_CHART" -n kube-system --version 0.31.8 \
      --set-string scheduler.name=kube-scheduler-plugins --set-string controller.name=kube-scheduler-plugins-controller \
      --set-string scheduler.image="$SCHEDULER_IMAGE" \
      --set-string controller.image="$SCHEDULER_CONTROLLER_IMAGE" --post-renderer "$RENDERER" --include-crds)
    image_refs=$(printf '%s\n' "$rendered" | python3 "$RENDERER" images)
    refs=()
    [[ -z "$image_refs" ]] || mapfile -t refs <<< "$image_refs"
    for node in "${INSTALL_NODES[@]}"; do
      printf -v remote_args '%q ' "${NODE_RUNTIMES[$node]}" "$CRI_ENDPOINT" "$DOCKER_BIN" "$CRICTL_BIN" "${refs[@]}"
      ssh "${SSH_ARGS[@]}" "$SSH_USER@${SSH_HOSTS[$node]}" "bash -s -- $remote_args" <<'VERIFY_RELEASE_IMAGES'
set -euo pipefail
runtime=$1; endpoint=$2; docker=$3; crictl=$4; shift 4
for image in "$@"; do
  if [[ "$runtime" == docker ]]; then "$docker" image inspect "$image" >/dev/null
  else "$crictl" --runtime-endpoint "$endpoint" inspecti "$image" >/dev/null; fi
done
VERIFY_RELEASE_IMAGES
    done
    "${H[@]}" upgrade --install kube-scheduler-plugins "$SCHEDULER_CHART" -n kube-system --version 0.31.8 \
      --set-string scheduler.name=kube-scheduler-plugins --set-string controller.name=kube-scheduler-plugins-controller \
      --set-string scheduler.image="$SCHEDULER_IMAGE" \
      --set-string controller.image="$SCHEDULER_CONTROLLER_IMAGE" --post-renderer "$RENDERER" --wait --timeout 25m ;;
esac
  fi
```

## 8. 检查设备插件；确有需要才安装

与脚本默认行为相同，本节默认只检查。若现场尚未部署设备插件，确认清单适配硬件后将 `SKIP_DEVICES=false` 再执行；不要同时重复部署占用相同设备资源或端口的 HCU/HCU 组件。

```bash
"${K[@]}" get daemonsets -n kube-system
if [[ "$SKIP_DEVICES" != true ]]; then
  for legacy in dcu-device-plugin dcu-exporter dcu-label-node; do
    [[ -z "$("${K[@]}" get daemonset "$legacy" -n kube-system --ignore-not-found -o name)" ]] ||
      python3 -c 'import sys; sys.exit(sys.argv[1])' "Legacy $legacy still exists in kube-system; migrate HCU device components before installing HCU components (exporter host port 16080 is shared)."
  done
  python3 "$RENDERER" < "$ROBUST_SRC/deploy/hygon-devices.yaml" | "${K[@]}" apply -f -
  "${K[@]}" rollout status daemonset/hcu-device-plugin -n kube-system --timeout=10m
  "${K[@]}" rollout status daemonset/hcu-exporter -n kube-system --timeout=10m
  "${K[@]}" rollout status daemonset/hcu-label-node -n kube-system --timeout=10m
  "${K[@]}" rollout status daemonset/rdma-shared-dp-ds -n kube-system --timeout=10m
fi
```

## 9. 创建平台命名空间、运行目录和新凭据

必须在安装 SaFE 与创建 OpenSearch CR 前完成。已有 Secret 会校验并保留；首次生成密码时不显示密码、不写入源码或宿主机配置文件。下面的短时 Pod 用同一个管理员密码生成 bcrypt，完成后删除。

```bash
"${K[@]}" create namespace primus-safe --dry-run=client -o yaml | "${K[@]}" apply -f -
  "${K[@]}" create namespace primus-robust --dry-run=client -o yaml | "${K[@]}" apply -f -
  mkdir -p "$RESULTS_DIR"
  for runtime_dir in "$AGENT_RUNTIME_ROOT/state" "$AGENT_RUNTIME_ROOT/journal"; do
    if [[ ! -d "$runtime_dir" ]]; then mkdir -p "$runtime_dir"; chmod 0755 "$runtime_dir"; fi
  done
  if ! [[ -n "$("${K[@]}" get secret primus-robust-logs-admin-password -n primus-robust --ignore-not-found -o name)" ]]; then
  password="Aa1!$(openssl rand -hex 24)"
    "${K[@]}" create secret generic primus-robust-logs-admin-password -n primus-robust \
      --from-literal=username=admin --from-literal=password="$password" >/dev/null
    unset password
  fi
"${K[@]}" get secret primus-robust-logs-admin-password -n primus-robust -o json | jq -e --arg key username '(.data[$key] // "" | length)>0' >/dev/null
"${K[@]}" get secret primus-robust-logs-admin-password -n primus-robust -o json | jq -e --arg key password '(.data[$key] // "" | length)>0' >/dev/null
  if ! [[ -n "$("${K[@]}" get secret primus-safe-image -n primus-safe --ignore-not-found -o name)" ]]; then
    "${K[@]}" create secret generic primus-safe-image -n primus-safe \
      --type=kubernetes.io/dockerconfigjson --from-literal='.dockerconfigjson={"auths":{}}' >/dev/null
  fi
  # Generate the security index configuration BEFORE the OpenSearch CR is created.
  if ! [[ -n "$("${K[@]}" get secret primus-robust-logs-security-config -n primus-robust --ignore-not-found -o name)" ]]; then
  hash_pod="primus-opensearch-password-hash-$(date +%s)"
    cat <<YAML | "${K[@]}" create -f -
apiVersion: v1
kind: Pod
metadata:
  name: $hash_pod
  namespace: primus-robust
spec:
  nodeSelector:
    ${SELECTOR%%=*}: "${SELECTOR#*=}"
  restartPolicy: Never
  automountServiceAccountToken: false
  containers:
    - name: hash
      image: $OPENSEARCH_IMAGE
      imagePullPolicy: IfNotPresent
      command: ["/bin/bash", "-ec"]
      args:
        - |
          export JAVA_HOME=/usr/share/opensearch/jdk
          /usr/share/opensearch/plugins/opensearch-security/tools/hash.sh -p "\$(cat /run/credentials/password)"
      resources:
        requests: {cpu: 100m, memory: 256Mi}
        limits: {cpu: "1", memory: 1Gi}
      volumeMounts:
        - {name: credentials, mountPath: /run/credentials, readOnly: true}
  volumes:
    - name: credentials
      secret:
        secretName: primus-robust-logs-admin-password
        items: [{key: password, path: password}]
YAML
    "${K[@]}" wait "pod/$hash_pod" -n primus-robust --for=jsonpath='{.status.phase}'=Succeeded --timeout=5m
    hash=$("${K[@]}" logs "$hash_pod" -n primus-robust | awk '/^\$2[aby]\$/ {hash=$0} END {print hash}')
    [[ ${#hash} == 60 ]] || python3 -c 'import sys; sys.exit(sys.argv[1])' "Hash generation failed; inspect Pod/$hash_pod."
    users=$(printf '_meta:\n  type: internalusers\n  config_version: 2\nadmin:\n  hash: "%s"\n  reserved: true\n  backend_roles: ["admin"]\n' "$hash")
    "${K[@]}" create secret generic primus-robust-logs-security-config -n primus-robust \
      --from-literal=internal_users.yml="$users" >/dev/null
    unset hash users
    "${K[@]}" delete pod "$hash_pod" -n primus-robust --wait=true
  fi
"${K[@]}" get secret primus-robust-logs-security-config -n primus-robust -o json | jq -e --arg key internal_users.yml '(.data[$key] // "" | length)>0' >/dev/null
```

## 10. 安装 PGO、Grafana Operator 和 SaFE

首次安装保留全部 Helm Hooks，用于初始化数据库、复制 OpenSearch 凭据并生成 SSH 密钥。已 deployed 的 Release 不自动升级；页面部署 runner 和仅覆盖选定节点的 canary RBAC 会按当前配置核对。

```bash
for component in primus-pgo grafana-operator primus-safe; do
  args=()
  [[ "$component" != primus-safe ]] || args=("${SAFE_HELM_ARGS[@]}")
release_status=$("${H[@]}" list -n primus-safe --all -o json | jq -r --arg n "$component" '.[] | select(.name==$n) | .status')
case "$release_status" in
  deployed) printf '复用已有 Release：%s/%s\n' primus-safe "$component" ;;
  pending-*) python3 -c 'import sys; sys.exit(sys.argv[1])' "Release "$component" 仍有未完成的 Helm 操作，请先处理" ;;
  *)
    rendered=$("${H[@]}" template "$component" "$SRC/SaFE/charts/$component" -n primus-safe "${args[@]}" --post-renderer "$RENDERER" --include-crds)
    image_refs=$(printf '%s\n' "$rendered" | python3 "$RENDERER" images)
    refs=()
    [[ -z "$image_refs" ]] || mapfile -t refs <<< "$image_refs"
    for node in "${INSTALL_NODES[@]}"; do
      printf -v remote_args '%q ' "${NODE_RUNTIMES[$node]}" "$CRI_ENDPOINT" "$DOCKER_BIN" "$CRICTL_BIN" "${refs[@]}"
      ssh "${SSH_ARGS[@]}" "$SSH_USER@${SSH_HOSTS[$node]}" "bash -s -- $remote_args" <<'VERIFY_RELEASE_IMAGES'
set -euo pipefail
runtime=$1; endpoint=$2; docker=$3; crictl=$4; shift 4
for image in "$@"; do
  if [[ "$runtime" == docker ]]; then "$docker" image inspect "$image" >/dev/null
  else "$crictl" --runtime-endpoint "$endpoint" inspecti "$image" >/dev/null; fi
done
VERIFY_RELEASE_IMAGES
    done
    "${H[@]}" upgrade --install "$component" "$SRC/SaFE/charts/$component" -n primus-safe "${args[@]}" --post-renderer "$RENDERER" --wait --timeout 25m ;;
esac
  if [[ "$component" == grafana-operator ]]; then
    "${K[@]}" wait crd/postgresclusters.postgres-operator.crunchydata.com crd/grafanas.grafana.integreatly.org --for=condition=Established --timeout=3m
  fi
done
  current=$("${K[@]}" get deployment primus-safe-resource-manager -n primus-safe -o json |
    python3 -c 'import json,sys; d=json.load(sys.stdin); c=next(c for c in d["spec"]["template"]["spec"]["containers"] if c["name"]=="primus-safe-resource-manager"); print(next((e.get("value", "") for e in c.get("env", []) if e["name"]=="PRIMUS_ADDON_RUNNER_IMAGE"), ""))')
  if [[ "$current" != "$ADDON_RUNNER_IMAGE" ]]; then
    printf '%s\n' "Updating built-in addon runner reference to $ADDON_RUNNER_IMAGE."
    "${K[@]}" set env deployment/primus-safe-resource-manager -n primus-safe \
      --containers=primus-safe-resource-manager "PRIMUS_ADDON_RUNNER_IMAGE=$ADDON_RUNNER_IMAGE"
    "${K[@]}" wait --for=create "deployment/primus-safe-resource-manager" -n primus-safe --timeout=5m; "${K[@]}" rollout status "deployment/primus-safe-resource-manager" -n primus-safe --timeout=10m
  fi

  # Reconcile this narrow prerequisite even when the platform release is reused.
  # Only hostfile targets receive get/patch on the core nodes/status subresource.
  manifest=$("${H[@]}" template primus-safe "$SRC/SaFE/charts/primus-safe" -n primus-safe \
    "${SAFE_HELM_ARGS[@]}" --show-only templates/rbac/addon-node-status-canary.yaml)
  [[ -n "$manifest" ]] || python3 -c 'import sys; sys.exit(sys.argv[1])' 'Node Agent canary RBAC rendered empty.'
  printf '%s\n' "$manifest" | "${K[@]}" apply -f -

"${K[@]}" wait certificate/primus-safe-cert -n primus-safe --for=condition=Ready --timeout=5m
for component in webhooks resource-manager job-manager apiserver web; do
  "${K[@]}" wait --for=create "deployment/primus-safe-$component" -n primus-safe --timeout=5m; "${K[@]}" rollout status "deployment/primus-safe-$component" -n primus-safe --timeout=10m
done
for key in id_rsa id_rsa.pub; do
  "${K[@]}" get secret primus-safe-ssh-proxy -n primus-safe -o json | jq -e --arg key "$key" '(.data[$key] // "" | length)>0' >/dev/null
done
"${K[@]}" get secret primus-safe-opensearch -n primus-safe -o json | jq -e --arg key password '(.data[$key] // "" | length)>0' >/dev/null
```

## 11. 创建 NodeFlavor，明确导入当前集群和节点

这里只导入节点文件中列出的节点，不启动自动节点发现或默认插件接管。此安装配置要求节点 CPU、内存、设备数量一致；异构节点应分别定义规格。

```bash
first=${INSTALL_NODES[0]}
  cpu=$("${K[@]}" get node "$first" -o jsonpath='{.status.capacity.cpu}')
  memory=$("${K[@]}" get node "$first" -o jsonpath='{.status.capacity.memory}')
  hcu=$("${K[@]}" get node "$first" -o jsonpath='{.status.capacity.hygon\.com/hcu}')
  ephemeral=$("${K[@]}" get node "$first" -o jsonpath='{.status.allocatable.ephemeral-storage}')
  [[ -n "$cpu" && -n "$memory" && -n "$hcu" && "$hcu" != 0 && -n "$ephemeral" && "$ephemeral" != 0 ]] || python3 -c 'import sys; sys.exit(sys.argv[1])' 'Node CPU/memory/HCU/ephemeral-storage is missing or zero.'
  for node in "${INSTALL_NODES[@]}"; do
    [[ "$("${K[@]}" get node "$node" -o jsonpath='{.status.capacity.cpu}')" == "$cpu" && \
       "$("${K[@]}" get node "$node" -o jsonpath='{.status.capacity.memory}')" == "$memory" && \
       "$("${K[@]}" get node "$node" -o jsonpath='{.status.capacity.hygon\.com/hcu}')" == "$hcu" ]] || python3 -c 'import sys; sys.exit(sys.argv[1])' 'Selected nodes are heterogeneous; define separate NodeFlavors instead of using this homogeneous profile.'
  done
release_status=$("${H[@]}" list -n primus-safe --all -o json | jq -r --arg n primus-safe-cr '.[] | select(.name==$n) | .status')
case "$release_status" in
  deployed) printf '复用已有 Release：%s/%s\n' primus-safe primus-safe-cr ;;
  pending-*) python3 -c 'import sys; sys.exit(sys.argv[1])' "Release primus-safe-cr 仍有未完成的 Helm 操作，请先处理" ;;
  *)
    rendered=$("${H[@]}" template primus-safe-cr "$SRC/SaFE/charts/primus-safe-cr" -n primus-safe \
    --set-string global.storage_class="$STORAGE_CLASS" --set nodeFlavors.hygonHcu.enabled=true \
    --set-string nodeFlavors.hygonHcu.name="$CLUSTER_ID" --set-string nodeFlavors.hygonHcu.cpu.product='Hygon C86' \
    --set-string nodeFlavors.hygonHcu.cpu.quantity="$cpu" --set-string nodeFlavors.hygonHcu.memory="$memory" \
    --set-string nodeFlavors.hygonHcu.hcu.product=BW --set-string nodeFlavors.hygonHcu.hcu.quantity="$hcu" \
    --set-string nodeFlavors.hygonHcu.extendedResources.ephemeral-storage="$ephemeral" --post-renderer "$RENDERER" --include-crds)
    image_refs=$(printf '%s\n' "$rendered" | python3 "$RENDERER" images)
    refs=()
    [[ -z "$image_refs" ]] || mapfile -t refs <<< "$image_refs"
    for node in "${INSTALL_NODES[@]}"; do
      printf -v remote_args '%q ' "${NODE_RUNTIMES[$node]}" "$CRI_ENDPOINT" "$DOCKER_BIN" "$CRICTL_BIN" "${refs[@]}"
      ssh "${SSH_ARGS[@]}" "$SSH_USER@${SSH_HOSTS[$node]}" "bash -s -- $remote_args" <<'VERIFY_RELEASE_IMAGES'
set -euo pipefail
runtime=$1; endpoint=$2; docker=$3; crictl=$4; shift 4
for image in "$@"; do
  if [[ "$runtime" == docker ]]; then "$docker" image inspect "$image" >/dev/null
  else "$crictl" --runtime-endpoint "$endpoint" inspecti "$image" >/dev/null; fi
done
VERIFY_RELEASE_IMAGES
    done
    "${H[@]}" upgrade --install primus-safe-cr "$SRC/SaFE/charts/primus-safe-cr" -n primus-safe \
    --set-string global.storage_class="$STORAGE_CLASS" --set nodeFlavors.hygonHcu.enabled=true \
    --set-string nodeFlavors.hygonHcu.name="$CLUSTER_ID" --set-string nodeFlavors.hygonHcu.cpu.product='Hygon C86' \
    --set-string nodeFlavors.hygonHcu.cpu.quantity="$cpu" --set-string nodeFlavors.hygonHcu.memory="$memory" \
    --set-string nodeFlavors.hygonHcu.hcu.product=BW --set-string nodeFlavors.hygonHcu.hcu.quantity="$hcu" \
    --set-string nodeFlavors.hygonHcu.extendedResources.ephemeral-storage="$ephemeral" --post-renderer "$RENDERER" --wait --timeout 25m ;;
esac
  server=$("${K[@]}" config view --minify -o jsonpath='{.clusters[0].cluster.server}')
  [[ "$server" != *localhost* && "$server" != *127.0.0.1* && "$server" != *'[::1]'* ]] || python3 -c 'import sys; sys.exit(sys.argv[1])' 'Imported kubeconfig server must be reachable from Pods.'
  if ! [[ -n "$("${K[@]}" get secret "primus-safe-cluster-$CLUSTER_ID-kubeconfig" -n primus-safe --ignore-not-found -o name)" ]]; then
    "${K[@]}" create secret generic "primus-safe-cluster-$CLUSTER_ID-kubeconfig" -n primus-safe \
      --from-file=config=<("${K[@]}" config view --minify --flatten --raw) >/dev/null
  fi
  if [[ -n "$("${K[@]}" get clusters.hygon.com "$CLUSTER_ID" --ignore-not-found -o name)" ]]; then
    "${K[@]}" get clusters.hygon.com "$CLUSTER_ID" -o json | jq -e '.spec.managementMode=="Imported" and (.spec.importPolicy.manageAddons!=true)' >/dev/null || python3 -c 'import sys; sys.exit(sys.argv[1])' 'Existing Cluster has incompatible management policy.'
  else
    cat <<YAML | "${K[@]}" create -f -
apiVersion: hygon.com/v1
kind: Cluster
metadata:
  name: $CLUSTER_ID
  annotations:
    primus-safe.hygon.com/robust-api-endpoint: http://robust-analyzer.primus-robust.svc.cluster.local:8085
spec:
  managementMode: Imported
  controlPlane: {}
  kubeconfigSecretRef:
    namespace: primus-safe
    name: primus-safe-cluster-$CLUSTER_ID-kubeconfig
    key: config
  importPolicy:
    autoDiscoverNodes: false
    labelNodes: true
    manageAddons: false
    allowClusterResourceMutation: true
    nodeFlavor: $CLUSTER_ID
    nodeTemplate: existing-cluster-noop
YAML
  fi
  "${K[@]}" wait "clusters.hygon.com/$CLUSTER_ID" --for=jsonpath='{.status.controlPlaneStatus.phase}'=Ready --timeout=10m
  for node in "${INSTALL_NODES[@]}"; do
    if [[ -n "$("${K[@]}" get nodes.hygon.com "$node" --ignore-not-found -o name)" ]]; then
      "${K[@]}" get nodes.hygon.com "$node" -o json | jq -e --arg cluster "$CLUSTER_ID" '.spec.cluster==$cluster' >/dev/null || python3 -c 'import sys; sys.exit(sys.argv[1])' "Node $node belongs to another SaFE Cluster."
      continue
    fi
    ip=$("${K[@]}" get node "$node" -o json | jq -er '[.status.addresses[]|select(.type=="InternalIP")|.address][0]')
    cat <<YAML | "${K[@]}" create -f -
apiVersion: hygon.com/v1
kind: Node
metadata:
  name: $node
  labels:
    primus-safe.cluster.id: $CLUSTER_ID
    primus-safe.node.id: $node
  annotations:
    primus-safe.node.imported: "true"
    primus-safe.node.template.installed: "true"
spec:
  cluster: $CLUSTER_ID
  hostname: $node
  port: $SSH_PORT
  privateIP: $ip
  nodeFlavor: {apiVersion: hygon.com/v1, kind: NodeFlavor, name: $CLUSTER_ID}
  nodeTemplate: {apiVersion: hygon.com/v1, kind: NodeTemplate, name: existing-cluster-noop}
YAML
  done
```

## 12. 授权并验证基准测试 SSH

将新生成 SSH Secret 的公钥加入当前普通账户的 authorized_keys；用临时 ssh-agent 验证私钥，不在磁盘另存私钥。需要每个目标节点允许该账户通过 SSH 访问。

```bash
key=$("${K[@]}" get secret primus-safe-ssh-proxy -n primus-safe -o jsonpath='{.data.id_rsa\.pub}' | base64 -d)
  for node in "${INSTALL_NODES[@]}"; do
    printf '%s\n' "$key" | ssh "${SSH_ARGS[@]}" "$SSH_USER@${SSH_HOSTS[$node]}" 'umask 077; mkdir -p ~/.ssh; touch ~/.ssh/authorized_keys; IFS= read -r key; grep -Fqx -- "$key" ~/.ssh/authorized_keys || printf "%s\n" "$key" >> ~/.ssh/authorized_keys; chmod 700 ~/.ssh; chmod 600 ~/.ssh/authorized_keys'
    ssh "${SSH_ARGS[@]}" "$SSH_USER@${SSH_HOSTS[$node]}" "test -r '$MEGATRON_SRC/pretrain_gpt.py' && test -d '$PRIMUSBENCH_SRC/examples' && test -w '$RESULTS_DIR'"
  done
  (
    eval "$(ssh-agent -s)" >/dev/null
    trap 'ssh-agent -k >/dev/null' EXIT
    "${K[@]}" get secret primus-safe-ssh-proxy -n primus-safe -o jsonpath='{.data.id_rsa}' | base64 -d | ssh-add -
    for node in "${INSTALL_NODES[@]}"; do
      ssh -p "$SSH_PORT" -o IdentityFile=none -o BatchMode=yes -o PreferredAuthentications=publickey "$SSH_USER@${SSH_HOSTS[$node]}" hostname
    done
  )
```

## 13. 安装 Robust：先 CRD，再 OpenSearch 与业务组件

此节保留与脚本一致的 OpenSearch 首次启动交接保护。不要仅运行普通 Helm --wait 而省略保护；不删除 PVC，不执行 unsafe-bootstrap，不拿历史仲裁恢复命令替代首次安装。

```bash
"${K[@]}" get secret primus-robust-logs-security-config -n primus-robust -o json | jq -e --arg key internal_users.yml '(.data[$key] // "" | length)>0' >/dev/null
  crds=$("${H[@]}" template primus-robust "$ROBUST_SRC" -n primus-robust \
    "${ROBUST_HELM_ARGS[@]}" --include-crds |
    python3 -c 'import sys,yaml; docs=[d for d in yaml.safe_load_all(sys.stdin) if d and d.get("kind")=="CustomResourceDefinition"]; assert docs; yaml.safe_dump_all(docs,sys.stdout,sort_keys=False)')
  # CRDs are shared API definitions: refuse to take ownership from another release.
  while IFS= read -r name; do
    if [[ -n "$("${K[@]}" get crd "$name" --ignore-not-found -o name)" ]]; then
      "${K[@]}" get crd "$name" -o json | jq -e '.metadata.annotations["meta.helm.sh/release-name"] == null or (.metadata.annotations["meta.helm.sh/release-name"]=="primus-robust" and .metadata.annotations["meta.helm.sh/release-namespace"]=="primus-robust")' >/dev/null || python3 -c 'import sys; sys.exit(sys.argv[1])' "CRD $name is owned by another Helm release."
    fi
  done < <(printf '%s\n' "$crds" | python3 -c 'import sys,yaml; print("\n".join(d["metadata"]["name"] for d in yaml.safe_load_all(sys.stdin)))')
  printf '%s\n' "$crds" | "${K[@]}" apply --server-side -f -
  while IFS= read -r name; do
    "${K[@]}" label "crd/$name" app.kubernetes.io/managed-by=Helm --overwrite
    "${K[@]}" annotate "crd/$name" meta.helm.sh/release-name=primus-robust meta.helm.sh/release-namespace=primus-robust --overwrite
    "${K[@]}" wait "crd/$name" --for=condition=Established --timeout=3m
  done < <(printf '%s\n' "$crds" | python3 -c 'import sys,yaml; print("\n".join(d["metadata"]["name"] for d in yaml.safe_load_all(sys.stdin)))')
  handoff_pid=""
  if ! [[ -n "$("${K[@]}" get opensearchcluster primus-robust-logs -n primus-robust --ignore-not-found -o name)" ]]; then
    # Start before Helm creates the CR. The guard holds the fresh operator only
    # after bootstrap/StatefulSet/security Job exist, before bootstrap retirement.
    python3 "$OPENSEARCH_HELPER" guard --context "$CONTEXT" --replicas "$OPENSEARCH_REPLICAS" \
      --audit-root "$OPENSEARCH_AUDIT_ROOT" --timeout "$OPENSEARCH_WAIT_SECONDS" &
    handoff_pid=$!
  fi
  if [[ -n "$handoff_pid" ]]; then
    trap 'kill -TERM "$handoff_pid" 2>/dev/null || true; wait "$handoff_pid" || true' EXIT
    trap 'exit 130' INT TERM
  fi
release_status=$("${H[@]}" list -n primus-robust --all -o json | jq -r --arg n primus-robust '.[] | select(.name==$n) | .status')
case "$release_status" in
  deployed) printf '复用已有 Release：%s/%s\n' primus-robust primus-robust ;;
  pending-*) python3 -c 'import sys; sys.exit(sys.argv[1])' "Release primus-robust 仍有未完成的 Helm 操作，请先处理" ;;
  *)
    rendered=$("${H[@]}" template primus-robust "$ROBUST_SRC" -n primus-robust "${ROBUST_HELM_ARGS[@]}" --post-renderer "$RENDERER" --include-crds)
    image_refs=$(printf '%s\n' "$rendered" | python3 "$RENDERER" images)
    refs=()
    [[ -z "$image_refs" ]] || mapfile -t refs <<< "$image_refs"
    for node in "${INSTALL_NODES[@]}"; do
      printf -v remote_args '%q ' "${NODE_RUNTIMES[$node]}" "$CRI_ENDPOINT" "$DOCKER_BIN" "$CRICTL_BIN" "${refs[@]}"
      ssh "${SSH_ARGS[@]}" "$SSH_USER@${SSH_HOSTS[$node]}" "bash -s -- $remote_args" <<'VERIFY_RELEASE_IMAGES'
set -euo pipefail
runtime=$1; endpoint=$2; docker=$3; crictl=$4; shift 4
for image in "$@"; do
  if [[ "$runtime" == docker ]]; then "$docker" image inspect "$image" >/dev/null
  else "$crictl" --runtime-endpoint "$endpoint" inspecti "$image" >/dev/null; fi
done
VERIFY_RELEASE_IMAGES
    done
    "${H[@]}" upgrade --install primus-robust "$ROBUST_SRC" -n primus-robust "${ROBUST_HELM_ARGS[@]}" --post-renderer "$RENDERER" --wait --timeout 25m ;;
esac
  if [[ -n "$handoff_pid" ]]; then
    wait "$handoff_pid" || python3 -c 'import sys; sys.exit(sys.argv[1])' 'OpenSearch startup handoff failed; inspect the detailed message and audit above.'
    trap - EXIT INT TERM
  fi
  "${K[@]}" wait --for=create "deployment/opensearch-operator-controller-manager" -n primus-robust --timeout=5m; "${K[@]}" rollout status "deployment/opensearch-operator-controller-manager" -n primus-robust --timeout=10m
  "${K[@]}" wait --for=create "statefulset/primus-robust-logs-nodes" -n primus-robust --timeout=5m
  "${K[@]}" wait --for=create "pod/primus-robust-logs-nodes-0" -n primus-robust --timeout=5m
  "${K[@]}" wait pod/primus-robust-logs-nodes-0 -n primus-robust --for=condition=Ready --timeout=15m
  "${K[@]}" wait --for=create "job/primus-robust-logs-securityconfig-update" -n primus-robust --timeout=5m
  "${K[@]}" wait job/primus-robust-logs-securityconfig-update -n primus-robust --for=condition=Complete --timeout=15m
  "${K[@]}" wait --for=create "deployment/robust-analyzer" -n primus-robust --timeout=5m; "${K[@]}" rollout status "deployment/robust-analyzer" -n primus-robust --timeout=10m
  python3 "$DATABASE_HELPER" initialize --context "$CONTEXT" --cluster "$ROBUST_DB_CLUSTER" --database "$ROBUST_DB_NAME" --user "$ROBUST_DB_USER" --audit-root "$OPENSEARCH_AUDIT_ROOT"
python3 "$OPENSEARCH_HELPER" verify --context "$CONTEXT" --replicas "$OPENSEARCH_REPLICAS" --audit-root "$OPENSEARCH_AUDIT_ROOT" --timeout "$OPENSEARCH_WAIT_SECONDS"
```

成功条件包括正式 OpenSearch 节点及有效投票配置、安全配置 Job、数据库基线和权限、真实日志写入/读回/清理探针。Pod Running、Helm deployed 或单独的 green/yellow 都不能替代这些验收。PGO/OpenSearch 运行配置由 Secret 初始化，不需要人工替换密码或恢复旧证书。

## 14. 注册页面组件模板

本节与 install.sh 的 addons 阶段一致，只注册模板，不安装三个可选组件。默认镜像、节点选择器和 node-agent 运行目录从本次变量生成。

```bash
values=$(python3 - "$SELECTOR" "$AGENT_RUNTIME_ROOT" "$AGENT_IMAGE" "$ANALYSIS_IMAGE" "$NOTIFICATION_IMAGE" <<'PY'
import sys,json
selector,root,agent,analysis,notification=sys.argv[1:]
key,value=selector.split('=',1)
def image(ref):
    assert '@' not in ref and ':' in ref.rsplit('/',1)[-1], 'Use a tagged image for the UI training components'
    repo,tag=ref.rsplit(':',1)
    return {'repository':repo,'tag':tag,'pullPolicy':'IfNotPresent'}
print(json.dumps({'nodeAgent':{'node_agent':{'node_selector':{key:value},'image_reference':agent,'image':agent,
 'state_root':root+'/state','log_root':root+'/state','journal_root':root+'/journal'},
 'installer':{'selector':selector,'runtimeRoot':root}},
 'trainingAnalysis':{'image':image(analysis),'nodeSelector':{key:value}},
 'trainingNotification':{'image':image(notification),'nodeSelector':{key:value}}}))
PY
)
  # Structured Helm arguments; no generated .install/values/credential file.
  CATALOG_HELM_ARGS=(
    --set-json "nodeAgent=$(jq -c .nodeAgent <<< "$values")"
    --set-json "trainingAnalysis=$(jq -c .trainingAnalysis <<< "$values")"
    --set-json "trainingNotification=$(jq -c .trainingNotification <<< "$values")"
  )


release_status=$("${H[@]}" list -n primus-safe --all -o json | jq -r --arg n primus-safe-platform-addons '.[] | select(.name==$n) | .status')
case "$release_status" in
  deployed) printf '复用已有 Release：%s/%s\n' primus-safe primus-safe-platform-addons ;;
  pending-*) python3 -c 'import sys; sys.exit(sys.argv[1])' "Release primus-safe-platform-addons 仍有未完成的 Helm 操作，请先处理" ;;
  *)
    rendered=$("${H[@]}" template primus-safe-platform-addons "$SRC/SaFE/addons/catalog" -n primus-safe "${CATALOG_HELM_ARGS[@]}" --post-renderer "$RENDERER" --include-crds)
    image_refs=$(printf '%s\n' "$rendered" | python3 "$RENDERER" images)
    refs=()
    [[ -z "$image_refs" ]] || mapfile -t refs <<< "$image_refs"
    for node in "${INSTALL_NODES[@]}"; do
      printf -v remote_args '%q ' "${NODE_RUNTIMES[$node]}" "$CRI_ENDPOINT" "$DOCKER_BIN" "$CRICTL_BIN" "${refs[@]}"
      ssh "${SSH_ARGS[@]}" "$SSH_USER@${SSH_HOSTS[$node]}" "bash -s -- $remote_args" <<'VERIFY_RELEASE_IMAGES'
set -euo pipefail
runtime=$1; endpoint=$2; docker=$3; crictl=$4; shift 4
for image in "$@"; do
  if [[ "$runtime" == docker ]]; then "$docker" image inspect "$image" >/dev/null
  else "$crictl" --runtime-endpoint "$endpoint" inspecti "$image" >/dev/null; fi
done
VERIFY_RELEASE_IMAGES
    done
    "${H[@]}" upgrade --install primus-safe-platform-addons "$SRC/SaFE/addons/catalog" -n primus-safe "${CATALOG_HELM_ARGS[@]}" --post-renderer "$RENDERER" --wait --timeout 25m ;;
esac
```

## 15. 完成与 install.sh 一致的最终验收

以下检查全部通过后，平台安装才算完成。OpenSearch verify 会创建、读取并清除随机安装探针，并非纯只读请求。

```bash
for component in training kuberay; do
  if [[ "$component" == training ]]; then namespace=$TRAINING_OPERATOR_NAMESPACE; deployment=$TRAINING_OPERATOR_DEPLOYMENT; release=training-operator
  else namespace=$KUBERAY_NAMESPACE; deployment=$KUBERAY_DEPLOYMENT; release=$KUBERAY_RELEASE; fi
  plan=$(python3 "$OPERATOR_HELPER" inspect --context "$CONTEXT" --component "$component" --namespace "$namespace" --deployment "$deployment" --release "$release")
  printf '%s\n' "$plan" | jq .
  [[ "$(jq -r .state <<< "$plan")" == healthy ]]
done
  python3 "$DATABASE_HELPER" verify --context "$CONTEXT" --cluster "$ROBUST_DB_CLUSTER" --database "$ROBUST_DB_NAME" --user "$ROBUST_DB_USER" --audit-root "$OPENSEARCH_AUDIT_ROOT"
python3 "$OPENSEARCH_HELPER" verify --context "$CONTEXT" --replicas "$OPENSEARCH_REPLICAS" --audit-root "$OPENSEARCH_AUDIT_ROOT" --timeout "$OPENSEARCH_WAIT_SECONDS"
  "${K[@]}" wait grafana/grafana -n primus-safe --for=condition=GrafanaReady=True --timeout=10m
  "${K[@]}" wait --for=create "deployment/grafana-deployment" -n primus-safe --timeout=5m; "${K[@]}" rollout status "deployment/grafana-deployment" -n primus-safe --timeout=10m
  "${K[@]}" get addontemplates.hygon.com node-agent.0.2.0 training-analysis.0.1.0 training-notification.0.1.0 >/dev/null
  curl --noproxy '*' --fail --silent --show-error --max-time 20 "http://$PUBLIC_IP:32494/lens/grafana/api/health"
  printf '\n'
  "${K[@]}" get clusters.hygon.com,nodes.hygon.com -o wide
  "${H[@]}" list -A
  python3 "$SRC/SaFE/bootstrap/verify-web-manuals.py" --context "$CONTEXT" \
    --manifest "$SRC/Web/apps/safe/src/pages/Manuals/user-manual-version.json"
  printf '%s\n' "Installation checks completed. UI: http://$PUBLIC_IP:32494"
  printf '%s\n' 'node-agent / training-analysis / training-notification are NOT installed by this script; deploy them from the Helm template page.'
  printf '%s\n' 'Create workspaces in the UI with replica counts and shared volumes. Configure your own notification webhook.'
  printf '%s\n' 'Validate actual training/logs/monitoring/TensorBoard/benchmark behavior before handing over production work.'
```

模板控制器只在首次获取时初始化默认值缓存；更新模板后同步缓存，确保页面展示本次镜像：

```bash
python3 - "${K[@]}" <<'REFRESH_BUILTIN_VALUES'
import json,subprocess,sys
k=sys.argv[1:]
for name in ['node-agent.0.2.0','training-analysis.0.1.0','training-notification.0.1.0']:
    t=json.loads(subprocess.check_output(k+['get','addontemplates.hygon.com',name,'-o','json'],text=True))
    v=t['spec'].get('helmDefaultValues','')
    if not v: continue
    p=json.dumps({'status':{'helmStatus':{'values':v,'valuesYaml':v}}})
    subprocess.run(k+['patch','addontemplates.hygon.com',name,'--subresource=status','--type=merge','-p',p],check=True,stdout=subprocess.DEVNULL)
print('Builtin template value caches refreshed')
REFRESH_BUILTIN_VALUES
```

## 16. 在页面安装可选组件并验证训练


打开第 15 节输出的页面地址，进入 `/addontemplate?type=helm`（使用本次 `PUBLIC_IP`），选择已导入集群，检查 Values 后按顺序部署：

| 顺序 | 模板 | Release | 命名空间 |
| --- | --- | --- | --- |
| 1 | node-agent.0.2.0 | node-agent | primus-safe |
| 2 | training-analysis.0.1.0 | training-analysis | primus-safe |
| 3 | training-notification.0.1.0 | training-notification | training-notification-system |

node-agent 依赖 resource-manager，使用 integrated 安装器生成锁和 canary 并验收；不要用缺少集群身份参数的裸 Helm install 替代。training-analysis 依赖 Robust/OpenSearch 的真实日志链路，分析组件正常后再部署通知。机器人地址由用户配置，不交付旧 token。当前通知版本持久化 Running 历史，首次进入通知“已开始运行”，真实再次进入才通知“已重新进入运行状态”。

已有同名有效 Release 时，页面关联并验收现有安装，不自动升级。删除内置 Addon 页面记录不等于卸载底层组件。完成后检查：

```bash
"${K[@]}" -n primus-safe rollout status daemonset/primus-safe-node-agent --timeout=10m
"${K[@]}" -n primus-safe rollout status deployment/training-analysis --timeout=5m
"${K[@]}" -n training-notification-system rollout status deployment/training-notification --timeout=5m
"${K[@]}" get addons.hygon.com
```

再创建小规模 PyTorchJob 和 RayJob，验证调度、真实日志写入与页面读取、CPU/内存/HCU 曲线、TensorBoard、基准测试及通知。Ray 模板已将与 KubeRay Operator 的同机限制改为权重 100 的优先避开，允许单节点运行；PyTorchJob 模板没有禁止与 Training Operator 同机的硬规则。实际业务报错按 Pod 事件和日志定位，不把所有 Pending 都当作资源不足。

## 17. 中断、升级与卸载

中断后保留本次 context、现场变量和失败现场。重新检查镜像及两个训练控制器的状态，再从失败章节继续。不要重复生成已有密码或 SSH 密钥，不要通过删除 CRD/PVC 或强制移除 finalizer 来跳过失败。

若改用统一入口续作，先将本手册现场变量同步至脚本的 SITE CONFIG（本节不是手动安装的必经步骤）：

```bash
# 只读预检，不执行安装。
bash "$SRC/SaFE/bootstrap/install.sh" --dry-run
# 查看阶段后，自行选择失败阶段继续。
bash "$SRC/SaFE/bootstrap/install.sh" --list-steps
# 示例，确认后执行；脚本仍会先检查镜像、节点及训练控制器。
# bash "$SRC/SaFE/bootstrap/install.sh" --from robust
```

页面里的内置组件已有 Release 时只关联，不自动升级。修改 analysis/notification 业务代码后需构建新业务镜像并更新模板默认镜像；已安装组件按其现有配置执行明确的 Helm upgrade。Chart 模板变更还需更新 addon-runner 与 Resource Manager 中的内置 Chart 副本。

卸载先检查范围，再由操作者交互确认：

```bash
bash "$SRC/SaFE/bootstrap/uninstall.sh" --dry-run
# 确认计划后执行：
# bash "$SRC/SaFE/bootstrap/uninstall.sh"
```

卸载的两个训练控制器选项相互独立，默认 n。选择 y 将删除对应 CR 实例（包含跨命名空间对象）、控制器、CRD、专用命名空间及相关资源；选择 n 则保留。共享资源、确认后新建的资源或阻塞 finalizer 会使卸载停止。源码、镜像和 Kubernetes 基础设施保留；PVC/PV 数据及运行文件是否删除由各自选项决定。

## 18. 与统一入口的步骤对应

| install.sh 阶段 | 本手册 |
| --- | --- |
| preflight / images | 第 1—4 节 |
| nodes / operators | 第 5—6 节 |
| foundation / devices | 第 7—8 节 |
| secrets / safe | 第 9—10 节 |
| cluster / ssh | 第 11—12 节 |
| robust / addons / verify | 第 13—15 节 |
| 页面部署，不由脚本自动安装 | 第 16 节 |

本手册的命令和参数已按当前源码对照，并做语法、清单与模拟验证；修改文档不会触发部署，不能据此声称已经在空集群完成端到端实装。

## 19. 已有集群升级到本次 HCU 镜像

本节用于维护窗口内升级已有环境，不需要重新执行基础设施安装、Secret 生成、数据库初始化或安装整个集群。先将本次两个镜像归档加载到对应 Pod 会调度到的节点，并核对 Image ID；共享目录中存在 tar 文件不代表节点容器运行时已经加载镜像。

先备份当前配置，保留现有地址、存储、节点范围和 node-agent 的锁、anchor、运行目录。以下命令沿用前文的同一 Bash 会话、`K`/`H` 数组与现场变量：

```bash
UPGRADE_BACKUP="$SHARED_ROOT/write/hcu-upgrade-$(date +%Y%m%dT%H%M%S)"
umask 077
mkdir -p "$UPGRADE_BACKUP"
"${H[@]}" get values primus-safe -n primus-safe -a -o json > "$UPGRADE_BACKUP/safe.json"
"${H[@]}" get values primus-safe-cr -n primus-safe -a -o json > "$UPGRADE_BACKUP/safe-cr.json"
"${H[@]}" get values primus-robust -n primus-robust -a -o json > "$UPGRADE_BACKUP/robust.json"
"${H[@]}" get values node-agent -n primus-safe -a -o json > "$UPGRADE_BACKUP/node-agent.json"
"${H[@]}" get values primus-safe-platform-addons -n primus-safe -a -o json > "$UPGRADE_BACKUP/catalog.json"
"${K[@]}" get nodeflavors.hygon.com,nodes.hygon.com,workspaces.hygon.com -o yaml > "$UPGRADE_BACKUP/resources.yaml"
"${K[@]}" get daemonsets -n kube-system -o yaml > "$UPGRADE_BACKUP/devices.yaml"
```

确认没有仍请求 `hygon.com/dcu` 的运行任务，再迁移设备插件。不要在旧 HCU 任务仍运行时直接替换设备管理组件。HCU 标签组件生成的硬件标签和 `hygon.com/hcu` allocatable 都应存在。本次 HCU v3 清单使用 `METRICS_LEVEL=low` 并显式设置 `ENABLE_METRICS` 为页面所需 18 项；现场全量 high 采集曾出现进程崩溃，不能直接改回全量。RDMA 使用 `feature.node.kubernetes.io/rdma.available=true`，保留原有三个 RDMA 节点。两个 exporter 默认共用主机端口 16080，不能重复占用：

```bash
"${K[@]}" get pods -A -o json | python3 -c 'import json,sys; d=json.load(sys.stdin); found=[p["metadata"]["namespace"]+"/"+p["metadata"]["name"] for p in d["items"] if p.get("status",{}).get("phase") not in ("Succeeded","Failed") and any("hygon.com/dcu" in str(c.get("resources",{})) for c in p["spec"].get("containers",[])+p["spec"].get("initContainers",[]))]; print("\n".join(found) if found else "No active HCU resource requests"); sys.exit(bool(found))'
"${K[@]}" delete daemonset dcu-device-plugin dcu-exporter dcu-label-node -n kube-system --ignore-not-found --wait=true
"${K[@]}" apply -f "$ROBUST_SRC/deploy/hygon-devices.yaml"
"${K[@]}" rollout status daemonset/hcu-device-plugin -n kube-system --timeout=10m
"${K[@]}" rollout status daemonset/hcu-exporter -n kube-system --timeout=10m
"${K[@]}" rollout status daemonset/hcu-label-node -n kube-system --timeout=10m
```

上面的设备清单按 HCU 硬件标签选择节点。多租户集群应先审查其节点范围和 RDMA 映射；本次现场原有两个 HCU 节点的设备服务均保留。若业务模板或 ConfigMap 曾手工定制，先比较 Helm 渲染结果，保留现场定制。升级平台时显式传入全部六个镜像，关闭仅供首次安装的 Hook：

```bash
"${H[@]}" upgrade primus-safe "$SRC/SaFE/charts/primus-safe" -n primus-safe \
  -f "$UPGRADE_BACKUP/safe.json" \
  --set-string "apiserver.image=$APISERVER_IMAGE" \
  --set-string "resource_manager.image=$RESOURCE_MANAGER_IMAGE" \
  --set-string "job_manager.image=$JOB_MANAGER_IMAGE" \
  --set-string "webhooks.image=$WEBHOOKS_IMAGE" \
  --set-string "web.image=$WEB_IMAGE" \
  --set-string "resource_manager.addon_runner_image=$ADDON_RUNNER_IMAGE" \
  --post-renderer "$RENDERER" --no-hooks --wait --timeout 10m
"${H[@]}" upgrade primus-robust "$ROBUST_SRC" -n primus-robust \
  -f "$UPGRADE_BACKUP/robust.json" \
  --set-string workload-manager.workload.k8s.gpuResourceName=hygon.com/hcu \
  --post-renderer "$RENDERER" --no-hooks --wait --timeout 10m
```

新 Webhook 就绪后，将原 NodeFlavor 的设备资源切换到 HCU，保留原 CPU、内存、设备数量和名称。执行前先 server dry-run 验证现场校验规则；若其他版本禁止修改该字段，应改为新建 HCU NodeFlavor 并迁移引用，不能绕过校验。

```bash
"${K[@]}" patch nodeflavors.hygon.com "$CLUSTER_ID" --type=merge \
  -p '{"spec":{"gpu":{"resourceName":"hygon.com/hcu"}}}' --dry-run=server -o name
"${H[@]}" upgrade primus-safe-cr "$SRC/SaFE/charts/primus-safe-cr" -n primus-safe \
  -f "$UPGRADE_BACKUP/safe-cr.json" \
  --set-string nodeFlavors.hygonHcu.hcu.resourceName=hygon.com/hcu \
  --no-hooks --wait --timeout 5m
"${K[@]}" annotate nodes.hygon.com "${INSTALL_NODES[@]}" primus-safe.gpu.resource.name=hygon.com/hcu --overwrite
mapfile -t HCU_WORKSPACES < <("${K[@]}" get workspaces.hygon.com -o json | python3 -c 'import json,sys; c=sys.argv[1]; print("\n".join(x["metadata"]["name"] for x in json.load(sys.stdin)["items"] if x.get("spec",{}).get("cluster")==c))' "$CLUSTER_ID")
if ((${#HCU_WORKSPACES[@]})); then
  "${K[@]}" annotate workspaces.hygon.com "${HCU_WORKSPACES[@]}" primus-safe.gpu.resource.name=hygon.com/hcu --overwrite
fi
```

node-agent 升级使用原 Helm 配置，只替换镜像和 HCU 选择器，不重新生成锁、anchor 或运行目录：

```bash
python3 - "$UPGRADE_BACKUP/node-agent.json" "$UPGRADE_BACKUP/node-agent-hcu.json" "$AGENT_IMAGE" <<'UPGRADE_AGENT'
import json,sys
v=json.load(open(sys.argv[1])); n=v['node_agent']
n['image']=n['image_reference']=sys.argv[3]
n.setdefault('node_selector',{}).pop('hygon.com/dcu',None)
n['node_selector']['hygon.com/hcu']='true'
with open(sys.argv[2],'w') as f: json.dump(v,f)
UPGRADE_AGENT
"${H[@]}" upgrade node-agent "$SRC/SaFE/node-agent/charts/node-agent" -n primus-safe \
  -f "$UPGRADE_BACKUP/node-agent-hcu.json" --no-hooks --wait --timeout 10m
```

页面模板也需显式升级，复用原配置并替换 node-agent 镜像与设备选择器；只重复首次安装章节会复用 deployed Release，不能达到升级效果：

```bash
python3 - "$UPGRADE_BACKUP/catalog.json" "$UPGRADE_BACKUP/catalog-hcu.json" "$AGENT_IMAGE" <<'UPGRADE_CATALOG'
import json,sys
v=json.load(open(sys.argv[1])); n=v['nodeAgent']['node_agent']
n['image']=n['image_reference']=sys.argv[3]
n.setdefault('node_selector',{}).pop('hygon.com/dcu',None)
n['node_selector']['hygon.com/hcu']='true'
with open(sys.argv[2],'w') as f: json.dump(v,f)
UPGRADE_CATALOG
"${H[@]}" upgrade primus-safe-platform-addons "$SRC/SaFE/addons/catalog" -n primus-safe \
  -f "$UPGRADE_BACKUP/catalog-hcu.json" --no-hooks --wait --timeout 5m
python3 - "${K[@]}" <<'REFRESH_BUILTIN_VALUES'
import json,subprocess,sys
k=sys.argv[1:]
for name in ['node-agent.0.2.0','training-analysis.0.1.0','training-notification.0.1.0']:
    t=json.loads(subprocess.check_output(k+['get','addontemplates.hygon.com',name,'-o','json'],text=True))
    v=t['spec'].get('helmDefaultValues','')
    if not v: continue
    p=json.dumps({'status':{'helmStatus':{'values':v,'valuesYaml':v}}})
    subprocess.run(k+['patch','addontemplates.hygon.com',name,'--subresource=status','--type=merge','-p',p],check=True,stdout=subprocess.DEVNULL)
print('Builtin template value caches refreshed')
REFRESH_BUILTIN_VALUES
```

页面内置组件对已存在的 Release 只做关联，不会自动升级，即使 Addon Values 已变化也是如此。手工 Helm 升级后，应同步 Addon 的镜像和选择器配置；控制器会自动读取实际 Helm revision 与状态。`primus-safe.hygon.com/manual-platform-install=true` 是首次安装的组件授权标记，不是升级开关。

最后确认所有目标 Deployment/DaemonSet 就绪、HCU 标签和设备数量正确，VictoriaMetrics 中 `up{job="hcu-exporter"}` 为 1，三个核心 `hcu_*` 指标非空，Grafana 面板与页面资源字段使用 HCU。若部署了独立 HCU Prometheus，应另行应用 `SaFE/monitoring/hcu-prometheus-config.yaml` 并重载其配置。

## 20. RayJob 原生恢复与统一重启预算

页面的自动重启次数 `N` 是整个训练的总重启上限：首次启动不占额度，首次 RayJob 的 `spec.backoffLimit=N`。关闭自动重启即 `N=0`，也关闭 KubeRay 原生重试。KubeRay 执行正常恢复；原生进入失败终态就结束 Workload，不再使用同一个 `maxRetry` 开始另一轮 SaFE 重试。

原生恢复链路连续 5 分钟无进展，或 training-analysis 发现本轮训练故障但 KubeRay 判为 SUCCEEDED/Complete 时，SaFE 才能用剩余额度重建 RayJob。这次重建占 1 次，新对象的 `backoffLimit` 仅分配扣除它之后的余额。例如 `N=3`，原生已重试 1 次，SaFE 重建再用 1 次，新 RayJob 的 `backoffLimit=1`。Pod 原地重建不等于应用重新提交，KubeRay 的最后一次失败也不额外算成一次重启。

预算保存在 Workload annotation `primus-safe.hygon.com/ray-retry-budget`，保留每次 dispatch、RayJob UID、原生预算和计数。不要删除或复制这个运行时 annotation 来增加额度。旧 UID 通过 finalizer 结算后才能重新分配；过期事件和控制器重启不会刷新预算。原生已经选定的重试按额度预留，选定后即使尚在启动阶段也不会返还，避免兜底与原生推进竞争而超额。运行中的预算固定于首次 dispatch，修改次数应创建新的训练任务；缺失旧历史的任务不会被自动授予额外外层预算。

当前配套镜像是本节开头 `JOB_MANAGER_IMAGE` 的统一预算版本和 `KUBERAY_IMAGE` 的原生恢复版本。KubeRay 上游固定提交与构建补丁位于 `SaFE/charts/kuberay-operator-patches/v1.4.2/`，不能用未打补丁的原版 `v1.4.2` 替代并声称已修复 head 丢失链路。

离线交付需包含真实镜像归档，并在全部目标调度节点核对镜像 ID。job-manager 归档通过第 1 节 `IMAGE_ARCHIVES` 或目录扫描导入；KubeRay 使用 `KUBERAY_IMAGE_ARCHIVE`。镜像只在 m09r2n09 缓存时不能调度到其他未加载节点。

`install.sh` 仍复用已有健康控制器和 deployed 平台 Release，不自动升级。已有集群在维护窗口按第 19 节升级 job-manager；KubeRay 单独使用原 Helm release 升级。先保存原 Helm values 和现场 Deployment，比较并将手工修改的 nodeSelector、resources、env 等纳入升级 values；`--reuse-values` 无法保留只存在于 Deployment 的手工修改。已有任务仍运行时，不通过重跑首次安装来升级或重置任务预算。

示例沿用前文 `K`、`H` 和已创建的 `UPGRADE_BACKUP`，先完成镜像分发与现场配置审查，再执行：

```bash
"${H[@]}" get values "$KUBERAY_RELEASE" -n "$KUBERAY_NAMESPACE" -a -o json > "$UPGRADE_BACKUP/kuberay-values.json"
"${K[@]}" get deployment "$KUBERAY_DEPLOYMENT" -n "$KUBERAY_NAMESPACE" -o json > "$UPGRADE_BACKUP/kuberay-deployment.json"
# 将现场 Deployment 中需保留的手工设置合并进 kuberay-values.json 后再升级。
"${H[@]}" upgrade "$KUBERAY_RELEASE" "$KUBERAY_CHART" -n "$KUBERAY_NAMESPACE" \
  -f "$UPGRADE_BACKUP/kuberay-values.json" \
  --set-string "image.repository=${KUBERAY_IMAGE%:*}" \
  --set-string "image.tag=${KUBERAY_IMAGE##*:}" --wait --timeout 10m
"${K[@]}" -n "$KUBERAY_NAMESPACE" rollout status "deployment/$KUBERAY_DEPLOYMENT" --timeout=10m
"${K[@]}" -n primus-safe rollout status deployment/primus-safe-job-manager --timeout=10m
```

Ready 只表示控制器就绪。升级后先确认 `primus-safe/primus-job-manager` Lease 的 holderIdentity 属于新版本 Pod，再创建验收任务；新 Pod Ready 时旧 Pod 仍可能短暂持有 leader。本轮回归还核对了运行进程的二进制 SHA256。另建隔离测试任务验证 `N=0/1/3` 分别最多启动 1/2/4 次；原生耗尽后 dispatch 不增加；卡住兜底与原生合计不超过 N；删除旧对象后历史仍保留。共享 operator、节点和网络故障注入须单独确认。测试记录目录为 `/path/to/code/job_record/raybudget-20261030`。

## 21. training-analysis 原生恢复终态修复版本

`ANALYSIS_IMAGE` 当前默认使用 `training-analysis:ray-analysis-recovery-20261106-v1`，并包含第 29 节的成功状态核对。原生恢复终态判定沿用此前修复：KubeRay 的 `jobDeploymentStatus=Complete/Failed/Suspended` 才开始收尾；单次应用 `FAILED` 出现在 `Running/Retrying/Initializing` 时继续发现 submitter 和分析日志。PyTorchJob 仍依据 `Succeeded/Failed=True` 条件收尾，日志识别规则保持原有行为。

旧版回退归档为 `$IMAGE_ARCHIVE_DIR/training-analysis-ray-native-terminal-20261030-v1.tar`；当前版本归档见第 29 节。在所有符合 analysis 节点选择器的目标节点加载并核对 Image ID 后再升级；共享盘有 tar 不代表节点运行时已加载。首次安装沿用本手册的镜像导入与页面模板流程。已经存在的 analysis Release 不会因默认值变化而自动升级，需要单独执行维护升级。

以下命令沿用前文现场变量及已创建的 `UPGRADE_BACKUP`。升级前比较当前 Deployment 与 Helm values，将手工修改的节点、资源、环境变量等纳入 values；仅 `--reuse-values` 无法保证保留只存在于 Deployment 的手工修改。当前 Chart 使用 `Recreate`，analysis 会短暂重启并从已持久化 Session/Shard 状态恢复，训练任务本身不因此重启。不要删除历史分析 CRD、Session、Event 或 Shard。

```bash
"${H[@]}" get values training-analysis -n primus-safe -a -o json > "$UPGRADE_BACKUP/training-analysis-values.json"
"${K[@]}" get deployment training-analysis -n primus-safe -o json > "$UPGRADE_BACKUP/training-analysis-deployment.json"
"${H[@]}" upgrade training-analysis "$ANALYSIS_SRC/charts/training-analysis" -n primus-safe \
  -f "$UPGRADE_BACKUP/training-analysis-values.json" \
  --set-string "image.repository=${ANALYSIS_IMAGE%:*}" \
  --set-string "image.tag=${ANALYSIS_IMAGE##*:}" --wait --timeout 10m
"${K[@]}" -n primus-safe rollout status deployment/training-analysis --timeout=10m
"${K[@]}" -n primus-safe get lease training-analysis-leader -o yaml
```

确认新 Pod 已取得 leader、运行镜像/二进制与交付一致，`/readyz` 和 `/livez` 正常；分别验证 RayJob 和 PyTorchJob 的日志进入 Session/Event。同步已有 Addon 的 values、页面 AddonTemplate 默认值及缓存中的镜像版本；只更新 Deployment 会造成页面仍显示旧版本，后续安装也可能选择旧镜像。页面模板可按第 19 节的 catalog 升级和第 15 节的缓存刷新流程更新，保留 node-agent、notification 和其他组件配置。

analysis 默认 NetworkPolicy 拒绝入站。通过 Pod readiness、容器内回环或同节点 Pod IP 验证健康；API server 的 Pod 代理请求可能受此策略阻止，不应为探测而放开入站。

源码修复、回归和发布记录：`/path/to/code/job_record/analysis-terminal-20261030`。


### node-agent 与 SaFE 使用同一部署节点集合

安装 hostfile 声明 SaFE 部署节点，安装脚本以 `primus-safe.install.cluster=<CLUSTER_ID>` 标记成员。`global.installation_selector` 保存这个标识；默认按 existing_cluster_name 生成，不用手填节点名。更换 hostfile 后，节点同步脚本添加新成员标签、移除旧成员的同一标签，并拒绝接管其他安装的成员标签；只修改成员标签，不删除节点或训练任务。自定义 SELECTOR 必须使用专属 primus-safe.install.* 成员标签，不能用通用GPU标签或主机名替代成员标识；Agent 和 canary 复用同一选择器。

Resource Manager 使用既有 RBAC 管理权限每10秒读取匹配节点，维护 canary ClusterRole 的精确 resourceNames，仅授予核心 nodes/status get/patch。新增、替换、移出成员后自动同步；集合为空时 rules=[]，不会转为全部节点授权。读节点失败时不扩大权限；不接管其他 release 的同名角色或绑定。

同一控制器同步页面 node-agent 模板及其状态缓存；创建安装任务时再次按目标 SaFE 的配置绑定选择器，不能用旧页面输入扩大范围。集成 Agent Chart 优先采用 installation_selector，避免默认GPU标签额外缩小范围。已有受管集成 Agent 的 nodeSelector 同步更新；不会创建 Agent、改镜像/监控/状态配置或修改独立 Agent。实际运行仍受节点就绪、污点与运行时检查约束。

`resource_manager.addon_canary_nodes` 仅保留为旧配置字段，不再需要维护，控制器始终以 SaFE 部署成员为准。父 Chart 初始渲染空规则，等待同步器填入精确名单；canary 最多等待30秒授权同步，然后在任何策略/Condition写入前拒绝。不会为动态适配授予所有 Kubernetes 节点的 nodes/status 权限。

离线普通镜像标签只用于查找，所有目标上的 --version 证明通过后才使用实际不可变镜像 ID。registry仍要求manifest摘要，Agent二进制必须包含真实sourceDigest/buildDigest。addon-runner 与 Agent 是不同镜像，不应靠随意改tag绕过身份校验。原有失败安装记录仍需重新创建，不会自动部署Agent或启动GPU巡检。


既有 Helm release 使用 `--reuse-values` 升级时，不应恢复旧的 RM/runner 镜像。请使用新 Chart 并带上 `-f SaFE/bootstrap/node-agent-scope-images.yaml`（只包含两个新镜像和清空旧兼容名单，不包含节点名），以及本站的 global.installation_selector。完整安装脚本已自动协调。2026-11-03 已完成正式 Helm 升级，RM/runner/成员选择器及空兼容名单均已写入发布记录；本轮核对并保留了在线 PrimusBench 目录和其他组件配置。


### 2026-11-03 正式 Helm 发布及三个修复镜像离线包

`primus-safe` 已完成正式 Helm 升级，状态 `deployed`，RM/runner 镜像、安装成员选择器和旧兼容名单已持久化。以 `helm status primus-safe -n primus-safe` 查询当前 revision；本次为 revision 4。SaFE 选择器仍为安装成员标识，不是写死节点名。Agent 页面模板使用先前已验证的 `primus-safe/node-agent:sha256-c183558f6920`，没有部署或启动 Agent。

增量包（仅本轮三个镜像，不是完整平台包）：

```text
/path/to/image-staging/primus-safe-node-agent-scope-20261103.tar.gz
/path/to/image-staging/primus-safe-node-agent-scope-20261103.tar.gz.sha256
/path/to/image-staging/primus-safe-node-agent-scope-20261103.images.json
```

内容：Resource Manager `primus-safe/resource-manager:node-agent-scope-20261103-v1`、addon-runner `primus-safe/addon-runner:sha256-6a7b33f62f4c`、Agent `primus-safe/node-agent:sha256-c183558f6920`。目标 SaFE 部署节点均需预加载这三个镜像，其余组件继续加载原有完整交付包。

```bash
sha256sum -c /path/to/image-staging/primus-safe-node-agent-scope-20261103.tar.gz.sha256
docker load -i /path/to/image-staging/primus-safe-node-agent-scope-20261103.tar.gz
```

后续使用已修改源码升级时保留本轮镜像配置：

```bash
helm upgrade primus-safe ./SaFE/charts/primus-safe -n primus-safe --reuse-values \
  -f ./SaFE/bootstrap/node-agent-scope-images.yaml --no-hooks --wait --timeout 5m
```

本次发现源码目录数据与在线数据不一致，已使用 Chart 原有 `primusbench.catalogJSON` 覆盖字段将当前在线目录写入 Helm values，避免改变训练输入；Job Manager 两个未配置的新路径变量保持不注入，未触发其重启。将来升级 PrimusBench 目录应单独审阅后再清除此覆盖值。完整安装脚本新增可选 `PRIMUSBENCH_CATALOG_JSON_FILE`：指定时校验JSON并通过 --set-file 传入，不指定则沿用 Chart/复用发布的默认行为。

执行记录、发布前后值、渲染差异、归档镜像ID和校验日志：`/path/to/code/job_record/helm-release-20261103/`。


## 22. PrimusBench 独立目录升级与 checksum 验证

在 `SaFE/bootstrap/install.sh` 顶部填写 `BENCH_CHECK_ROOT`，或分别填写 `MEGATRON_SRC`、
`COOKBOOK_SRC`、`PRIMUSBENCH_SRC`。默认使用同级 `Megatron-LM-das`、`train-cookbook-das`、
`primusbench`；运行目录和用户数据路径仍按各自参数配置。

训练脚本由 `examples/**/train_*.sh` 自动发现。当前现场有 48 个训练脚本，数量只是当前观察结果，
增加或删除脚本后不需要修改安装器中的固定数量。

脚本内容或训练手册更新后，先重新生成目录：

```bash
BENCH_CHECK_ROOT=/path/to/code/bench_check
MEGATRON_SRC="$BENCH_CHECK_ROOT/Megatron-LM-das"
COOKBOOK_SRC="$BENCH_CHECK_ROOT/train-cookbook-das"
PRIMUSBENCH_SRC="$BENCH_CHECK_ROOT/primusbench"
python3 "$PRIMUSBENCH_SRC/tools/generate_metadata.py" "$PRIMUSBENCH_SRC" \
  --cookbook-root "$COOKBOOK_SRC" --output-dir "$PRIMUSBENCH_SRC/generated"
```

已有发布默认复用；修改文件后再次运行普通安装入口不会自动升级已部署的 SaFE。执行专项升级：

```bash
SRC=/path/to/code/primus-safe
bash "$SRC/SaFE/bootstrap/install.sh" --upgrade-primusbench --dry-run
bash "$SRC/SaFE/bootstrap/install.sh" --upgrade-primusbench
```

专项升级读取当前 Helm values，保留现场其他组件配置，并预览资源差异；只允许更新
apiserver、Job Manager、Resource Manager 三个 Deployment 和 PrimusBench catalog ConfigMap。
出现无关资源差异时停止。升级前备份当前 values 和 manifest，使用 `--no-hooks` 避免重跑初始化任务，
等待滚动更新；失败时由 Helm 原子升级回滚。不要并发执行两个 Helm 升级。

目录 JSON 原始字节与 SHA256 同次写入发布。ConfigMap 使用 JSON 字符串编码保留原始换行，
避免格式转换造成校验值变化。旧参数 `PRIMUSBENCH_CATALOG_JSON_FILE` 作为目录文件路径别名保留；
选定文件须与共享 `primusbench/generated/model_cases.json` 一致，避免页面目录与模型 Pod 使用不同案例。

验证运行配置：

```bash
kubectl -n primus-safe rollout status deployment/primus-safe-apiserver
kubectl -n primus-safe rollout status deployment/primus-safe-job-manager
kubectl -n primus-safe exec deploy/primus-safe-apiserver -- sh -c '
  printenv PRIMUSBENCH_MODEL_CATALOG_SHA256
  sha256sum "$PRIMUSBENCH_MODEL_CATALOG_FILE"
'
kubectl -n primus-safe exec deploy/primus-safe-job-manager -- sh -c '
  printenv PRIMUSBENCH_MODEL_CODE_HOST_PATH
  printenv PRIMUSBENCH_SOURCE_HOST_PATH
  printenv PRIMUSBENCH_COOKBOOK_HOST_PATH
'
```

Job Manager 应分别指向 `Megatron-LM-das`、`primusbench`、`train-cookbook-das`。
新建模型任务的 Pod 分别只读挂载到 `/opt/Megatron-LM-das`、`/opt/primusbench-source`、
`/opt/train-cookbook-das`，训练脚本读取 `/opt/primusbench-source/examples`；数据集扩展在 Pod 私有目录编译。
已有任务的 Pod 挂载不会随控制器升级自动改变。

在已登录页面刷新 `/preflight/ws`，选择工作空间，确认模型目录正常加载。
页面模型接口为 `/api/v1/opsjobs/primusbench/models?workspaceId=<工作空间ID>`，成功应返回 HTTP 200；
接口需要正常登录凭据，未登录返回 401，不能将 401 当作 checksum 修复验证通过。

新镜像归档与校验文件：

```text
/path/to/image-staging/primus-safe_job-manager_ray-analysis-recovery-20261106-v1.tar
/path/to/image-staging/primus-safe_job-manager_ray-analysis-recovery-20261106-v1.tar.sha256
```

专项升级只验证页面所需目录和配置，不启动训练。实际训练前，还需初始化训练代码的固定版本子模块：

```bash
git -C "$MEGATRON_SRC" submodule update --init --recursive
bash "$SRC/SaFE/bootstrap/install.sh" --check-primusbench-paths
```

节点 `DiskPressure=True` 时应先恢复磁盘容量；该节点不适合接收新训练任务。
新手册未提供旧版性能数值表时，目录不会虚构吞吐量基线，部分模型可能只有运行结果而没有性能评分。


### 2026-11-03 现场升级验收

- Helm `primus-safe` 已由 revision 4 升级为 revision 5，状态 `deployed`；apiserver 和 Job Manager 滚动更新完成。
- 实际发布差异仅包含 PrimusBench catalog ConfigMap、apiserver Deployment、Job Manager Deployment。
- 运行中的 Job Manager 镜像为 `primus-safe/job-manager:ray-analysis-recovery-20261106-v1`，二进制 SHA256 已与本次构建产物核对一致。
- `PRIMUSBENCH_MODEL_CODE_HOST_PATH` 指向 `bench_check/Megatron-LM-das`，`PRIMUSBENCH_SOURCE_HOST_PATH` 指向 `bench_check/primusbench`，`PRIMUSBENCH_COOKBOOK_HOST_PATH` 指向 `bench_check/train-cookbook-das`；两个安装节点均可读取相同共享目录。
- 当前自动发现 48 个训练脚本；Chart/共享目录、Helm values、ConfigMap 和 apiserver 容器内目录文件的 SHA256 均为 `d71b770b97d08c42a543fc7a9f83e456aecd676fee751f090db5bda9056be62a`。
- 已登录页面刷新后模型列表正常，用户确认无 checksum 错误；apiserver 日志记录模型列表接口返回 HTTP 200。
- 重复运行 `--upgrade-primusbench` 检测到配置一致后直接退出，Helm revision 保持不变。
- 离线归档 `primus-safe_job-manager_ray-analysis-recovery-20261106-v1.tar` 已保存在 `image-staging`，SHA256 为 `45595ad348827a4beccf9f6d3d295f28bd0331d5cda7d31678621401db9e3fe6`，同目录附有 `.tar.sha256` 文件。

上述目录升级阶段未启动 GPU 训练；当时缺少的 Megatron-Bridge、Megatron-Energon 已在后续模型环境修复中补齐。DiskPressure 节点仍需恢复后再接收训练任务。


### 2026-11-03 帮助页面 403 权限修复

Web 镜像使用 `primus-safe/safe-web:help-permissions-20261103-v1`。两份源手册文件修正为644，四个Web Dockerfile均在复制静态资源后规范目录755、文件644；不依赖构建机的umask，也不改为root worker或开放777。此次复用在线应用静态内容，仅修复权限，避免引入其他前端功能变化。

镜像增量包：`/path/to/image-staging/primus-safe-web-help-permissions-20261103.tar.gz`，同名`.sha256`校验文件及`.images.json`镜像清单。目标Web节点预加载该包。后续Helm升级保留 `--set-string web.image=primus-safe/safe-web:help-permissions-20261103-v1`；本次已通过正式Helm发布持久化该标签。

验收同时检查外层 `/help/user`、`/help/operations` 和实际内嵌 `/manuals/user/index.html`、`/manuals/operations/index.html`，避免仅外层SPA返回200而误认为正常。过程与验证记录在 `/path/to/code/job_record/help-403-20261103/`。未修改训练、Agent配置或帮助文档正文。


### 2026-11-03 模型训练环境修复

训练脚本及两份重写生成工具统一使用 `PRIMUSBENCH_ASSIGNED_HCU_COUNT`、
`PRIMUSBENCH_REQUESTED_HCU_COUNT` 等 HCU 变量。当前自动发现的全部脚本均经过分配证明、
进程数超配拒绝和缺失证明拒绝回归；脚本数量由扫描结果确定，不在生成器中固定。
用户保留的 `examples-00` 历史目录不参与此次修改或模型目录生成。

安装器顶部新增 `PRIMUSBENCH_MODEL_IMAGE`，Chart 对应 `primusbench.modelImage`。
Resource Manager 通过 `PRIMUSBENCH_DEFAULT_MODEL_IMAGE` 使用该默认值，仅模型任务采用此镜像；
页面明确填写的模型镜像优先。检查任务仍使用原 PrimusBench runtime 镜像。
本现场默认模型镜像为 `primus-safe/primusbench-model:py312-hcu-20261103-v1`，
来自现场已有 DTK 2610 / Python 3.12 镜像。当前固定版本 Megatron core 要求 Python >= 3.12，
不能直接使用旧 runtime 内的 Python 3.10 运行模型训练。

固定版本的 Megatron-Bridge 和 Megatron-Energon 子模块已补齐；离线缓存位于
`/path/to/primusbench-dependency-cache-20261103`，不更改上游子模块 URL 或版本。
模型与 Resource Manager 新镜像归档保存在 `image-staging`，文件分别为：

```text
primus-safe_primusbench-model_py312-hcu-20261103-v1.tar
primus-safe_resource-manager_model-hcu-20261103-v1.tar
```

每份归档附 `.tar.sha256` 校验文件。目标调度节点需要预加载默认模型镜像，
控制器节点需要预加载 Resource Manager 镜像。修改默认镜像后使用本节专项升级命令并检查 dry-run 差异。

运行中还需区分两类内存不足：`torch.OutOfMemoryError` 是 HCU 显存不足；Pod `OOMKilled`
且进程收到 SIGKILL 是容器主机内存超限。当前 GPT 案例在现场其他进程占用显存时无法分配 8 GiB 梯度缓冲，
不要停止无关进程来完成验收。Mixtral 验证案例会超过原 100 GiB 容器内存上限，验证任务改为 256 GiB；
这只是验收任务配置，不擅自提高所有用户任务的默认资源。性能基线缺失时允许 UNRATED，不能据此声称性能达标。


本轮模型环境修复已正式发布为 Helm revision 8，Resource Manager 使用
`primus-safe/resource-manager:model-hcu-20261103-v1`，默认模型镜像为上述 Python 3.12 标签。
运行中 Resource Manager 二进制 SHA256 为
`cc5bed438444ebfd2b47091048b726ea42d087610ff65bc593f7b14eea522841`，与本次构建一致。
模型目录 SHA256 已更新为 `fc33b0f73e1f5b28d6fb4b5d0d07dc7b9fa158b17ecdf7ece5d7dfb0c487ad77`。
离线镜像 ID、大小和归档 SHA256 清单见 `image-staging/primusbench-model-hcu-20261103.images.json`。
按用户最新要求，本轮只验证训练能够执行，不等待完整基准或性能数据，不将单步训练作为性能验收。


### 模型训练执行验收最终结果（Helm revision 9）

后续训练还发现 Qwen 脚本使用过时的 `--use-qk-norm`，已改为当前框架支持的
`--qk-layernorm`，保留 Q/K 归一化语义。部分脚本原有固定 `--load/--save` 会绕过
checkpoint 开关，现已移除固定参数，只由显式开关控制。两份生成工具同步修复，
生成工具统一使用 `rewrite_hcu_megatron.py`，支持迁移带旧 marker 的训练脚本；当前脚本均通过重复运行幂等检查。

当前全部 48 个脚本重新通过 144 项 HCU 分配场景回归，另通过 checkpoint 开关检查：
关闭时不加载、不保存，开启时只使用指定路径。数量随实际脚本自动发现。

模型目录最终 SHA256 为 `383a521d4e179d1159a4e4a3f2f254d1eae156d13ff6170a6c779dcec339dcfa`，
已发布到 Helm revision 9。安装器路径检查通过，重复专项升级预览差异为空。

执行验收任务 `model-hcu-fix-174916` 在 m09r2n09 使用 8 个 HCU 进程，
页面模型镜像字段留空时自动选择 Python 3.12 默认镜像；三个独立源码目录挂载生效。
选用原有 `qwen3/train_qwen3_0.6B` 案例，保持模型结构及全局 batch 配置，
为兼容其 1 步学习率 warmup，最短验证设为 2 个训练步。
现场已有 Qwen tokenizer 与独立重编码验证数据匹配，原始数据集未修改。

2/2 训练步均完成，loss 为有限值，跳过与 NaN 次数均为 0。
按用户“能执行训练即可、不需要训练跑出数据”的要求，在进入后续评估后主动停止此验收任务，
未等待完整基准报告，不据此认定性能达标。平台历史若显示 stopped/failed，应结合主动停止记录判断，
不能将主动停止状态当作这两步训练失败。

验收证据：`/path/to/primusbench-model-hcu-fix-20261103-165734/acceptance`。
原 GPT/Mixtral 大案例仍受现场其他进程占用显存限制，未宣称其完整训练通过；
未停止或改动其他用户容器。256 GiB 是本次验收任务的内存配置，不是所有任务默认值。


### 2026-11-03 中英文用户手册更新

当前 Web 默认镜像为 `primus-safe/safe-web:user-guide-20261103-v1`。它以已部署的帮助权限修复镜像为基础，使用 `SaFE/addons/Dockerfile.web-incremental` 构建，只替换两份用户手册静态资源；其余应用文件与运维手册内容保持一致。静态目录755、文件644的构建权限规范继续生效，nginx worker身份保持不变。

中英文手册包含角色入口、提交前检查、PyTorchJob与RayJob创建流程、累计重启预算、checkpoint恢复前提、日志与分析、组件前置条件和常见问题，并保留全部47个页面参考。支持关键词/分类/主要角色组合筛选、结果计数与重置、展开/折叠、锚点与语言切换，以及HTTP环境下的复制降级。平台页面链接导航到顶层窗口，避免手册iframe中嵌套整个平台。

内容源位于 `Web/scripts/user-manual/guide-data.json`，渲染器为同目录 `generate.py`。维护后执行：

```bash
python3 Web/scripts/user-manual/generate.py
```

生成并检查 `Web/apps/safe/public/manuals/user/index.html` 和 `index.en.html`，再构建Web镜像。生成文件随源码保存，常规前端构建无需Python；修改内容源后必须先重新生成。命令示例只是格式说明，实际训练依赖自己的镜像、脚本、数据、存储及资源配置；文档更新验收不替代真实训练回归。

镜像离线包为 `/path/to/image-staging/primus-safe-web-user-guide-20261103.tar.gz`，附 `.sha256` 与同前缀 `.images.json`。在目标Web节点导入后，升级时保留 `--set-string web.image=primus-safe/safe-web:user-guide-20261103-v1`。新增节点须先预加载镜像或使用实际可访问的镜像仓库。

验收须同时访问 `/help/user` 外层路由与 `/manuals/user/index.html`、`/manuals/user/index.en.html` 实际正文，并用浏览器测试筛选、语言、锚点、复制及手机宽度布局。继续检查 `/help/operations` 与两份运维静态页可访问。发布仅允许Web Deployment镜像差异；过程、交互验证与镜像校验记录见 `/path/to/code/job_record/user-manual-20261103/`。


### 2026-11-03 用户手册旧缓存修复（v2）

当前Web默认镜像：`primus-safe/safe-web:user-guide-cache-20261103-v2`。此前新浏览器会话验收未覆盖旧缓存：固定的中文iframe地址、缺少Cache-Control的HTML会触发浏览器启发式缓存，可能导致英文已更新、中文仍是旧版。本轮已通过真实浏览器复现。

用户手册iframe、独立窗口及手册内部语言链接统一使用`v=userguide-20261103-v2`。两版正文显示同一发布标识，并含`primus-user-manual-version`元信息。`Web/nginx.safe.conf.template`及合并Web的`Web/nginx.conf`对`/manuals/`和SPA的`/index.html`配置`Cache-Control: no-store, no-cache, must-revalidate`，关闭这两处ETag与If-Modified-Since复用。首次更新请正常刷新当前平台页，让已打开的旧SPA加载新版本；不要求清空浏览器缓存。

内容仍由`Web/scripts/user-manual/guide-data.json`和`generate.py`维护。v3构建固化后，版本由内容源与生成器摘要自动生成，Vue读取同一份版本清单，无需再手工同步iframe版本。正常完整构建使用该Vue源码和新的nginx配置。

本次为避免发布工作区其他未审核前端变更，使用`Web/scripts/user-manual/patch-deployed-assets.py`对已部署Vite产物做受限增量构建：只改变手册组件计算URL的逻辑；活动JS文件统一换新名字并重写内部引用，反向替换证明其他模块内容不变；保留旧JS供已打开页面继续加载。`SaFE/addons/Dockerfile.web-manuals`同时复制静态产物与新的nginx模板，保持目录755、文件644。该受限构建不是完整前端重编译；脚本遇到无法识别的组件代码会中止，必须重新审查。

镜像离线包：`/path/to/image-staging/primus-safe-web-user-guide-cache-20261103-v2.tar.gz`，附`.sha256`及同前缀`.images.json`。目标Web节点预加载后，通过Helm设置`--set-string web.image=primus-safe/safe-web:user-guide-cache-20261103-v2`。

验收须保留旧中文缓存，用同一浏览器会话登录`/help/user`，检查全站中英文往返切换、手册内语言切换、iframe与独立窗口的版本标识一致，以及实际HTTP缓存头；不能只测新会话或200状态。记录目录：`/path/to/code/job_record/user-manual-cache-20261103/`。


### 2026-11-03 缓存修复的源码、构建与安装固化（v3）

该次交付的 Web 镜像为 `primus-safe/safe-web:user-guide-build-20261103-v3`，当时已同步安装脚本与 Chart 默认值。镜像包为 `/path/to/image-staging/primus-safe-web-user-guide-build-20261103-v3.tar.gz`，附 `.sha256` 与同前缀 `.images.json`。当前安装脚本使用第 30 节的新镜像，并通过 Helm 参数覆盖 Chart 中的历史默认值。

**唯一版本来源。** 修改`Web/scripts/user-manual/guide-data.json`后执行：

```bash
python3 Web/scripts/user-manual/generate.py
node Web/scripts/user-manual/check.mjs
```

生成器同时写入两份HTML和`Web/apps/safe/src/pages/Manuals/user-manual-version.json`。版本包含内容源与生成器的SHA256摘要；任何内容或生成器修改都会改变版本。Vue通过JSON导入同一版本，iframe、独立窗口、语言链接及HTML元信息一致，无需手工修改Vue字符串。生成文件与版本清单一起保存到源码库。

**完整重建。** `pnpm --filter ./apps/safe build`与`build-only`通过`Web/scripts/user-manual/build.mjs`在Vite前后校验源码及dist，保留Vite命令行参数。源码未生成、两版路由或章节缺失、HTML与清单哈希不同、内嵌组件版本过期、nginx缓存策略缺失均会导致失败。完整的`Web/Dockerfile`和`Web/Dockerfile.safe`已复制这些脚本及缓存配置到构建阶段；运行阶段仍保留目录755、文件644。构建本身只需Node，只有维护内容并重新生成时需要Python3。

**增量重建。** 三个受支持入口`Web/Dockerfile.safe.incremental`、`SaFE/addons/Dockerfile.web-incremental`、`SaFE/addons/Dockerfile.web-manuals`均强制复制新的nginx.safe.conf.template，执行镜像内SHA回执校验，并使用/start-safe.sh渲染配置；不能依赖旧基础镜像碰巧含有修复。先准备已构建dist，再生成回执：

```bash
# 在源码根目录执行。dist必须由同一源码版本构建。
node Web/scripts/user-manual/check.mjs --dist Web/apps/safe/dist --receipt-dir /absolute/build-context/manual-build
```

构建上下文须包含nginx.safe.conf.template及manual-build目录。Web/Dockerfile.safe.incremental的静态目录为apps/safe/dist；两个SaFE/addons入口使用dist。复制对应目录与配置到上下文后再docker build，BASE_IMAGE须为提供/start-safe.sh及envsubst的SaFE Web镜像。缺少回执/配置直接构建失败，混入旧中文、旧英文、旧应用入口或旧nginx模板会因SHA不符失败；不会静默生成回退镜像。修改打包内容后必须重新校验并生成回执，不能手改回执绕过。

**安装与部署验收。** install.sh的verify阶段会执行新的只读验收程序；逐步安装或手工Helm升级后也必须运行：

```bash
python3 "$SRC/SaFE/bootstrap/verify-web-manuals.py" --context "$CONTEXT" \
  --manifest "$SRC/Web/apps/safe/src/pages/Manuals/user-manual-version.json"
```

该程序等待Web滚动完成，逐个检查服务Pod中的中英文实际HTTP正文、版本、SHA和no-store缓存头，拒绝ETag复用。它只读取集群资源及Pod本地HTTP，不改账号、配置或数据。新装使用默认v3镜像；已有Release仍按原逻辑保留，不自动强制升级。如果沿用旧镜像，验收会明确失败，须按第19节升级匹配镜像再重跑，不能据此认定安装已完成。

当前打开的旧SPA需正常刷新一次以加载新入口；不要求清空浏览器缓存。构建检查防止源码/产物不一致，部署检查防止装错旧镜像；镜像仓库、外部代理或用户自行绕过受支持流程仍需另行核对。固化与验证记录见`/path/to/code/job_record/user-manual-build-20261103/`。


## 2026-11-05 training-notification 通知文案更新

`NOTIFICATION_IMAGE` 更新为 `primus-safe/training-notification:analysis-pending-20261105-v1`。任务失败且故障汇总暂为空时，立即通知“故障汇总：故障分析中”，随后仍按原逻辑推送解析事件。

镜像归档：`/path/to/image-staging/training-notification-analysis-pending-20261105-v1.tar`；同目录 `.tar.sha256` 文件用于校验。首次安装和页面模板使用上方新的默认镜像；已有通知组件需要显式升级其 Helm Release，重跑首次安装不会自动升级。


## 29. RayJob 训练故障与成功状态核对（2026-11-06）

本次配套镜像：

- Job Manager：`primus-safe/job-manager:ray-analysis-recovery-20261106-v1`
- training-analysis：`training-analysis:ray-analysis-recovery-20261106-v1`
- training-notification 保留现场版本，故障通知继续按原流程发送。

只有“training-analysis 识别到本轮训练故障 + KubeRay 判为 SUCCEEDED/Complete + 仍有重试次数”才补重启。KubeRay 正在恢复、已重启到新一轮，或者任务仍在运行时，不额外重启。没有剩余额度时，平台记录训练失败并保留原始 Ray 成功状态，不再启动新任务。

多节点、多进程和多个规则可能报告同一次失败。分析组件按 RayJob UID、调度次数、Ray submission ID、RayCluster 归属保存一个故障摘要；同一轮最多补重启一次，不按消息数量扣次数。旧轮次的延迟日志照常保留和通知，但不会触发新一轮重启。

重试继续使用 Workload 的 `primus-safe.hygon.com/ray-retry-budget` 账本。原生重试和平台补重启共用页面设置的总次数；补重启占一次，新 RayJob 只获得扣除后的余额。旧 RayJob 清理并结算后才能创建下一轮，不重置预算。

判最终成功前，Job Manager 等待 training-analysis 完成本轮日志收尾。正常结束会因此延后显示成功，时间取决于现有分析收尾配置；分析服务异常或日志无法完整读取时保持“等待分析”，不会直接放行成功。只对升级后新建的 RayJob 启用（annotation `analysis.primus-safe.io/success-review=v1`）；已有任务不回溯重启。未安装 training-analysis CRD 的集群沿用原成功判定；要使用本功能，必须先部署并保持该组件正常。

Job Manager 新增对 `traininganalysissessions.analysis.primus-safe.io` 的 get/list/watch 权限，已写入主 Chart 的 RBAC。跨集群部署也需给数据面连接账号相同的只读权限。training-analysis 不增加删除 Pod、修改 RayJob 或节点的权限。

升级顺序：备份现有两个 Release 的 values 和 Deployment，将镜像加载到调度节点，先升级 training-analysis，再升级主 Chart 的 Job Manager 和 RBAC。主 Chart 的其他 values 沿用现场配置。仅修改 install.sh 默认镜像不会升级已经存在的独立 training-analysis Release，需要单独维护升级。

镜像归档：

```text
/path/to/image-staging/primus-safe_job-manager_ray-analysis-recovery-20261106-v1.tar
/path/to/image-staging/training-analysis_ray-analysis-recovery-20261106-v1.tar
```

这是平台侧故障识别与重启。训练接着上次进度运行还需要任务自己启用 checkpoint，并让各轮重试使用相同的持久化 checkpoint 目录；不通过修改 verl 框架代码实现。

## 30. 本次安装镜像、改名和验证结果（2026-11-09）

### 默认镜像

`SaFE/bootstrap/install.sh` 和本文第 1 节已同步以下默认值。同名环境变量仍可覆盖，其他组件的脚本默认值保持不变。

| 参数 | 默认镜像 | 用途 |
|---|---|---|
| `APISERVER_IMAGE` | `primus-safe/apiserver:naming-validation-20261109-v1` | 平台 API Server |
| `WEB_IMAGE` | `primus-safe/safe-web:naming-validation-20261109-v1` | Web 页面 |
| `AGENT_IMAGE` | `primus-safe/node-agent:naming-validation-20261109-v1` | node-agent 页面部署模板 |

这三个镜像已保存到：

```text
/path/to/image-staging/primus-safe-naming-validation-20261109-093109.tar
/path/to/image-staging/primus-safe-naming-validation-20261109-093109.tar.sha256
```

归档大小为 3,652,085,248 字节，SHA-256 为 `03dce10e2c06d45a41acd6833c7f5ac2f46b970596810f308a1cc8652560cf3b`。包内只有上述三个镜像，其余组件仍需准备原有镜像包或节点缓存。

在使用 Docker 的目标节点上，可由安装人员校验并导入：

```bash
cd /path/to/image-staging
sha256sum -c primus-safe-naming-validation-20261109-093109.tar.sha256
docker load -i primus-safe-naming-validation-20261109-093109.tar
```

归档目录共享不代表节点镜像缓存共享；只在 09 节点部署时，只需准备 09 节点。若要让安装脚本检查并按需导入镜像，设置 `IMAGE_ARCHIVE_DIR=/path/to/image-staging`；留空仍跳过镜像检查和导入。

安装脚本通过 Helm 参数传入 API Server、Web 镜像，通过组件模板传入 node-agent 镜像。直接使用 Chart 安装时需显式指定这些镜像。**已有 Helm Release 不会因默认值变化而自动升级；node-agent 也不会随主安装脚本自动部署，需要在页面部署或单独升级。** 本次文件更新没有切换现有服务，也没有创建测试任务。

### 改名内容

以下为改名后的路径，均相对 `/path/to/code/primus-safe`。共 11 个文件，调用脚本、Chart、监控配置和相关说明中的引用已同步。

| 用途 | 当前路径 |
|---|---|
| 加载设备模块 | `Bench/addons/scripts/load_accelerator_module.sh` |
| 安装网络组件 | `Bench/preflight/install/install_anp.sh` |
| 基准检查中的 HSL 链路检测 | `Bench/preflight/node/config_check/gpu_hsl_link.sh` |
| 设备 Operator 模板 | `SaFE/charts/primus-safe-cr/templates/addon_template/accelerator-operator.v1.4.0.yaml` |
| 加载设备模块的模板 | `SaFE/charts/primus-safe-cr/templates/addon_template/load_accelerator_module.yaml` |
| 三个节点示例 | `SaFE/charts/primus-safe-cr/templates/nodes/mi300x-example.yaml`、`mi325x-example.yaml`、`mi355x-example.yaml`（同目录） |
| node-agent HSL 链路检测 | `SaFE/node-agent/pkg/monitors/scripts/gpu_hsl_link_010.sh` |
| 两个证书文件 | `Scripts/setup-certs/enterprise-issuing-ca.crt`、`Scripts/setup-certs/enterprise-root-ca.crt` |

node-agent 的检测编号仍为 `010`，59 个检测项及策略、Chart 配置摘要已同步；证书内容和签名没有变化。运行所需的架构名、驱动名、库名、API/CRD 标识、原始驱动日志匹配和真实外部地址保留原值，避免影响调用。

生成工具 `3rdparty/primusbench/hcu/tools/rewrite_hcu_megatron.py` 已统一 HCU 变量，不再固定训练脚本数量。已删除不可用的优化建议及 Dynamo、Infera 默认镜像，仍可传入自定义镜像。

### 已做的验证

下表记录改名后已经完成的检查。实际训练和基准任务尚未由助手提交，不能把页面可访问等同于任务能完整运行。

| 检查项 | 结果 |
|---|---|
| 训练脚本生成 | 当前发现的 48 个脚本，临时改写、重复生成、Shell 语法和卡数边界检查通过；48 只是本次脚本数 |
| Go 测试 | 5 个相关包通过；node-agent 全部 13 个包通过（与前述包有重叠） |
| Web 测试与构建 | 3 个测试文件共 25 项通过；生产构建、中英文手册校验通过 |
| node-agent 配置及 HSL 检测 | 59 个检测项与策略、Chart 一致；三种模拟场景退出码符合预期；09 节点实测退出码为 0 |
| 新镜像启动和页面 | API Server、Web 临时 Pod 就绪；三个任务页面路由及新静态资源返回 HTTP 200，临时 Pod 已清理 |
| node-agent Python 测试 | 147 项中 139 项通过、8 项失败；相同失败已在改名前基线复现，尚未修复 |
| 本次安装文件更新 | Shell 语法、默认镜像与归档对应关系、环境变量覆盖及离线模板渲染检查通过 |
| PyTorchJob、RayJob、PrimusBench 实际任务 | 未提交，待用户安装后验证 |

安装后请分别确认：PyTorchJob 和 RayJob 能创建、启动并产生训练日志；PrimusBench 模型列表正常，基准及模型测试能启动，日志和任务状态可查看。本次目标是能执行，不要求训练效果或产出数据。

改名明细、修改前备份及检查日志保存在仓库外：`/public/home/zhaoyu/.hygon-governance/platform-compliance/remediations/primus-safe/naming-20261109T093109Z/`。其中 `final-change-manifest.json` 记录逐文件变化，`整改结果.md` 记录验证详情和 8 项既有测试失败。
