#!/usr/bin/env bash
# Modified by Hygon Information Technology Co., Ltd., 2026.

# Copyright (C) 2025-2026, Advanced Micro Devices, Inc. All rights reserved.
# See LICENSE for license information.
# 在已有 Kubernetes 集群中从源码安装 Primus-SaFE。
set -Eeuo pipefail
umask 077

# ======================= 现场参数 / SITE CONFIG =======================
# 可在此填写，或通过同名环境变量传入。路径使用绝对路径，不含空白、引号、逗号或反斜线。
# 必填：已挂载且安装账户可写的共享运行目录，所有安装节点须以相同路径访问。
# 作用是存放 node-agent、opensearch 的状态文件和日志记录
# 末尾的 / 会自动去掉。默认 node-agent 子目录须位于 /public、/mnt 或 /srv 下；其他路径需覆盖 AGENT_RUNTIME_ROOT。
SHARED_ROOT=${SHARED_ROOT-/public/home/zhaoyu/zhougf/code/}
# 必填：安装机上的节点清单，每行一个 Kubernetes Node 名，支持空行和 # 注释。
NODE_FILE=${NODE_FILE-/public/home/zhaoyu/zhougf/code/open/cluster-manager-das/primus-safe/hostfile}
# 必填：集群中已有的 StorageClass 名称。例：managed-nfs-storage
STORAGE_CLASS=${STORAGE_CLASS-managed-nfs-storage}
# 控制台入口 IPv4 或主机名，不含协议和端口；留空使用首个节点的 InternalIP。例：saFE.example.com
PUBLIC_IP=${PUBLIC_IP-10.211.9.29}
# 通知中具体训练任务的浏览器入口，含协议和端口；留空使用 http://$PUBLIC_IP:32494。
# 通过端口映射访问时填写外部地址，例如 http://42.228.13.157:40937。
NOTIFICATION_WEB_BASE_URL=${NOTIFICATION_WEB_BASE_URL-}
# 平台内的集群标识，用于资源命名和节点标签。
CLUSTER_ID=${CLUSTER_ID:-k8s}
# 离线镜像包目录；留空跳过镜像检查和导入。填写后扫描第一层 .tar/.tar.gz/.tgz。
IMAGE_ARCHIVE_DIR=${IMAGE_ARCHIVE_DIR-}
# 可选：自建镜像和外部依赖分开归档时填写。需同时设置 IMAGE_ARCHIVE_DIR。
RELEASE_IMAGE_ARCHIVE_DIR=${RELEASE_IMAGE_ARCHIVE_DIR-}
# kubeconfig context，留空使用当前 context。
KUBE_CONTEXT=${KUBE_CONTEXT-}
# 安装机连接目标节点的普通账户，默认当前用户；需具备所选操作的权限。
SSH_USER=${SSH_USER:-${USER:-}}
# 仅启用镜像检查/导入且节点使用 containerd 时必填，例如 unix:///run/containerd/containerd.sock。
CRI_ENDPOINT=${CRI_ENDPOINT-}
# ============================ 现场参数结束 =============================

while [[ "$SHARED_ROOT" != / && "$SHARED_ROOT" == */ ]]; do
  SHARED_ROOT=${SHARED_ROOT%/}
done

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd -P)

# ============================ 高级配置 =================================
# 通常无需修改；标量参数可用同名环境变量覆盖。
# 源码默认随脚本定位，组件路径由 SRC 推导。源码须在各安装节点以相同路径可读。
SRC=${SRC:-$(cd -- "$SCRIPT_DIR/../.." && pwd -P)}
ROBUST_SRC=${ROBUST_SRC:-$SRC/3rdparty/primus-robust}
ANALYSIS_SRC=${ANALYSIS_SRC:-$SRC/3rdparty/training-analysis}
NOTIFICATION_SRC=${NOTIFICATION_SRC:-$SRC/3rdparty/training-notification}
PRIMUSBENCH_SRC=${PRIMUSBENCH_SRC:-$SRC/3rdparty/primusbench}

# 运行目录沿用现有布局；覆盖时需保证所有安装节点共享可见且安装账户可写。
RESULTS_DIR=${RESULTS_DIR:-$PRIMUSBENCH_SRC/result}
AGENT_RUNTIME_ROOT=${AGENT_RUNTIME_ROOT:-${SHARED_ROOT:+${SHARED_ROOT%/}/node-agent}}
OPENSEARCH_AUDIT_ROOT=${OPENSEARCH_AUDIT_ROOT:-$SHARED_ROOT/write}
SELECTOR=${SELECTOR:-primus-safe.install.cluster=$CLUSTER_ID}

# SSH：默认连接 Node InternalIP；地址不同才填写 NODE_SSH_HOSTS。
SSH_PORT=${SSH_PORT:-22}
SSH_IDENTITY_FILE=${SSH_IDENTITY_FILE:-}  # 安装机已有私钥路径；留空使用 SSH 默认认证。
SSH_BATCH_MODE=${SSH_BATCH_MODE:-no}     # yes=仅免密认证；no=允许交互密码。
NODE_SSH_HOSTS=${NODE_SSH_HOSTS:-}        # 例如 node-a=10.0.0.1 node-b=10.0.0.2。
DOCKER_BIN=${DOCKER_BIN:-docker}
CTR_BIN=${CTR_BIN:-ctr}
CRICTL_BIN=${CRICTL_BIN:-crictl}

# 以下为 Bash 数组，需在脚本内填写，不能通过普通环境变量传入。
# IMAGE_ARCHIVES 留空时自动扫描 IMAGE_ARCHIVE_DIR；仅目录非空时生效。
# 示例：IMAGE_ARCHIVES=(/public/images/core.tar /public/images/operators.tar)
IMAGE_ARCHIVES=()
# 补充清单未列出、运行时动态使用的镜像，填写完整镜像名和版本。
# 示例：EXTRA_IMAGES=(registry.example.com/team/worker:v1)
EXTRA_IMAGES=()

# 训练控制器：健康实例复用；仅缺失时需要本地源码/Chart 和相应镜像。
TRAINING_OPERATOR_SRC=${TRAINING_OPERATOR_SRC:-$SRC/3rdparty/training-operator}
TRAINING_OPERATOR_OVERLAY=${TRAINING_OPERATOR_OVERLAY:-$TRAINING_OPERATOR_SRC/manifests/overlays/standalone}
TRAINING_OPERATOR_IMAGE=${TRAINING_OPERATOR_IMAGE:-ghcr.io/kubeflow/training-v1/training-operator:v1-3f15cb8}
TRAINING_OPERATOR_NAMESPACE=${TRAINING_OPERATOR_NAMESPACE:-kubeflow}
TRAINING_OPERATOR_DEPLOYMENT=${TRAINING_OPERATOR_DEPLOYMENT:-training-operator}
KUBERAY_CHART=${KUBERAY_CHART:-$SRC/SaFE/charts/kuberay-operator-1.4.2.tgz}
KUBERAY_IMAGE=${KUBERAY_IMAGE:-primus-safe-kuberay-operator:v1.0.0}
KUBERAY_NAMESPACE=${KUBERAY_NAMESPACE:-ray-system}
KUBERAY_RELEASE=${KUBERAY_RELEASE:-kuberay-operator}
KUBERAY_DEPLOYMENT=${KUBERAY_DEPLOYMENT:-kuberay-operator}
KUBERAY_CPU=${KUBERAY_CPU:-1000m}
KUBERAY_MEMORY=${KUBERAY_MEMORY:-4Gi}
OPERATOR_WAIT_SECONDS=${OPERATOR_WAIT_SECONDS:-600}
# 归档默认来自通用镜像目录或节点缓存；仅镜像包放在其他共享路径时填写。
# 两项均仅在 IMAGE_ARCHIVE_DIR 非空且对应控制器缺失时生效。
TRAINING_OPERATOR_IMAGE_ARCHIVE=${TRAINING_OPERATOR_IMAGE_ARCHIVE-}
KUBERAY_IMAGE_ARCHIVE=${KUBERAY_IMAGE_ARCHIVE-}

# 交付镜像版本。覆盖时应与现场镜像包一致，不从归档文件名推断标签。
APISERVER_IMAGE=${APISERVER_IMAGE:-primus-safe-apiserver:v1.0.1}
RESOURCE_MANAGER_IMAGE=${RESOURCE_MANAGER_IMAGE:-primus-safe-resource-manager:v1.0.0}
JOB_MANAGER_IMAGE=${JOB_MANAGER_IMAGE:-primus-safe-job-manager:pending-hang-merged-20261119-v1}
WEBHOOKS_IMAGE=${WEBHOOKS_IMAGE:-primus-safe-webhooks:v1.0.1}
WEB_IMAGE=${WEB_IMAGE:-primus-safe-web:shanghai-notice-20261120-v1}
ADDON_RUNNER_IMAGE=${ADDON_RUNNER_IMAGE:-primus-safe-addon-runner:cas-retry-20261120-v2}
# AGENT、ANALYSIS、NOTIFICATION 镜像用于页面模板，本脚本不部署这三个组件。
# node-agent 默认运行 run_nhc，每 20 分钟一次。周期在 Addon 页面 Values 的 node_agent.nhc_interval_minutes 中设置。
# 故障策略：211 筛选后仍有故障时添加 NoSchedule 污点；005、008、206 继续上报故障，取消加污点。
AGENT_IMAGE=${AGENT_IMAGE:-primus-safe-node-agent:v1.0.0}
ANALYSIS_IMAGE=${ANALYSIS_IMAGE:-primus-safe-training-analysis:shanghai-time-20261119-v1}
NOTIFICATION_IMAGE=${NOTIFICATION_IMAGE:-primus-safe-training-notification:shanghai-time-20261119-v1}
# 未设置时使用交付版本；显式传空值时读取源码 Chart 的 primusbench.image。
PRIMUSBENCH_IMAGE=${PRIMUSBENCH_IMAGE-primus-safe-primusbench-runtime:v1.0.0}

# 日志与数据库默认值。OpenSearch auto=min(3,节点清单中的节点数)。
OPENSEARCH_WAIT_SECONDS=${OPENSEARCH_WAIT_SECONDS:-900}
ROBUST_DB_CLUSTER=${ROBUST_DB_CLUSTER:-robust-db}
ROBUST_DB_NAME=${ROBUST_DB_NAME:-robust}
ROBUST_DB_USER=${ROBUST_DB_USER:-robust}
OPENSEARCH_REPLICAS=${OPENSEARCH_REPLICAS:-auto}
# 基础 Chart 可覆盖为本地目录/归档；使用仓库引用时需要相应网络访问。
CERT_MANAGER_CHART=${CERT_MANAGER_CHART:-$SRC/SaFE/charts/cert-manager-v1.17.2.tgz}
INGRESS_CHART=${INGRESS_CHART:-$SRC/SaFE/charts/ingress-nginx-4.12.0.tgz}
SCHEDULER_CHART=${SCHEDULER_CHART:-$SRC/SaFE/charts/scheduler-plugins-0.31.8.tgz}
INGRESS_IMAGE_REGISTRY=${INGRESS_IMAGE_REGISTRY:-registry.k8s.io}
INGRESS_IMAGE_NAME=${INGRESS_IMAGE_NAME:-ingress-nginx/controller}
INGRESS_IMAGE_TAG=${INGRESS_IMAGE_TAG:-v1.12.0}
SCHEDULER_IMAGE=${SCHEDULER_IMAGE:-primus-safe-kube-scheduler:v1.0.0}
SCHEDULER_CONTROLLER_IMAGE=${SCHEDULER_CONTROLLER_IMAGE:-registry.k8s.io/scheduler-plugins/controller:v0.31.8}
# ============================ 高级配置结束 =============================

RENDERER="$SCRIPT_DIR/install-manifests.py"
IMAGE_HELPER="$SCRIPT_DIR/install-images.py"
OPENSEARCH_HELPER="$SCRIPT_DIR/install-opensearch.py"
DATABASE_HELPER="$SCRIPT_DIR/install-database.py"
OPERATOR_HELPER="$SCRIPT_DIR/install-operators.py"
export PYTHONDONTWRITEBYTECODE=1
IMAGE_PLAN=""
REQUIRED_IMAGES=()
PHASES=(images nodes operators foundation devices secrets safe cluster ssh robust addons verify)
FROM=images
DRY_RUN=false
ASSUME_YES=false
SKIP_SSH=false
CHECK_PRIMUSBENCH_PATHS=false
CHECK_LEGACY_DEVICES=false
SKIP_DEVICES=true   # 默认不执行文档第4节；如需设备插件，显式 --install-devices
CURRENT_PHASE=preflight
CONTEXT=""
declare -A SSH_HOSTS NODE_RUNTIMES SELECTED_NODES
SSH_ARGS=()
SAFE_HELM_ARGS=()
ROBUST_HELM_ARGS=()
CATALOG_HELM_ARGS=()
OPENSEARCH_POOLS=""
TRAINING_OPERATOR_PLAN=""
KUBERAY_PLAN=""
TRAINING_OPERATOR_MANIFEST=""
KUBERAY_MANIFEST=""
OPERATOR_REQUIRED_IMAGES=()
KUBERAY_HELM_ARGS=()

die() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }
log() { printf '\n[primus install] %s\n' "$*"; }
usage() {
  cat <<'EOF'
用法：bash install.sh [--dry-run] [--yes] [--from PHASE]
                      [--skip-ssh] [--install-devices] [--list-steps]

先填写顶部现场参数，或导出同名环境变量：
  必填：SHARED_ROOT、NODE_FILE、STORAGE_CLASS。可选 KUBE_CONTEXT、PUBLIC_IP、RELEASE_IMAGE_ARCHIVE_DIR。
  可选：PUBLIC_IP（留空取首个节点 InternalIP）、CLUSTER_ID（默认 k8s）、
        IMAGE_ARCHIVE_DIR（留空跳过镜像处理）、RELEASE_IMAGE_ARCHIVE_DIR、SSH_USER（默认当前用户）。
  条件必填：CRI_ENDPOINT，仅在启用镜像处理且节点使用 containerd 时填写。

NODE_FILE 每行一个 Kubernetes Node 名，支持空行和 # 注释。
路径使用绝对路径，不含空白、引号、逗号或反斜线。源码、运行目录与所用镜像包
需在所有安装节点以相同路径访问。PUBLIC_IP 填 IPv4 或主机名，不含协议和端口。
NOTIFICATION_WEB_BASE_URL 填浏览器访问平台的完整地址，用于通知中的具体任务链接。

默认安装基础组件、SaFE、PGO、Grafana 和 Robust，导入当前 Kubernetes 集群，
补装缺失的训练控制器，并准备 node-agent、training-analysis、training-notification
页面模板。这三个组件需在页面另行部署。Kubernetes、驱动和共享存储需提前准备。
健康的训练控制器和已部署的 Helm Release 会被复用；升级请按 INSTALL_SOURCE.md 操作。

--dry-run       执行预检查、清单渲染和 SSH 访问检查，不导入镜像或部署资源。
                SSH 是否提示密码或写入 known_hosts 由本机 SSH 配置决定。
--yes           跳过安装计划确认；SSH 仍可能提示输入密码。
--from PHASE    从指定阶段继续；镜像阶段（启用时）、节点标签和控制器检查仍先执行。
--list-steps    列出阶段后退出，不连接集群。
--skip-ssh      跳过基准测试 SSH 授权；仍执行预检查及启用后的镜像导入 SSH 操作。
--install-devices  安装 HCU/RDMA 设备组件；默认跳过。
--skip-devices  保留的兼容选项，作用与默认行为相同。
--check-primusbench-paths  仅检查本地基准源码，不连接集群。
--check-legacy-devices    仅检查当前集群的旧设备 DaemonSet。
-h, --help     显示帮助后退出。

镜像处理：填写 IMAGE_ARCHIVE_DIR 后扫描目录第一层的 .tar/.tar.gz/.tgz，
检查目标节点镜像并按需导入。账户需能访问 kubelet 使用的 Docker 或 containerd。
留空时不检查目录、独立控制器归档或节点镜像缓存，也不导入镜像。
源码路径、组件版本、SSH 选项及资源规格见高级配置区。
IMAGE_ARCHIVES 和 EXTRA_IMAGES 是 Bash 数组，需在脚本内填写。
EOF
}

while (($#)); do
  case "$1" in
    --dry-run) DRY_RUN=true; shift ;;
    --check-primusbench-paths) CHECK_PRIMUSBENCH_PATHS=true; shift ;;
    --yes) ASSUME_YES=true; shift ;;
    --from) (($# >= 2)) || die '--from requires a phase'; FROM=$2; shift 2 ;;
    --skip-ssh) SKIP_SSH=true; shift ;;
    --check-legacy-devices) CHECK_LEGACY_DEVICES=true; shift ;;
    --install-devices) SKIP_DEVICES=false; shift ;;
    --skip-devices) SKIP_DEVICES=true; shift ;;
    --print-uninstall-paths) printf '%s\n' "$SHARED_ROOT" "$TRAINING_OPERATOR_OVERLAY"; exit 0 ;;
    --list-steps) printf '%s\n' "${PHASES[@]}"; exit 0 ;;
    -h|--help) usage; exit 0 ;;
    *) die "Unknown option: $1. Use --help." ;;
  esac
done
[[ " ${PHASES[*]} " == *" $FROM "* ]] || die "Unknown phase: $FROM"
trap 'rc=$?; resume=$CURRENT_PHASE; [[ "$resume" != preflight ]] || resume=images; printf "\nSTOPPED in phase %s (exit %s). Inspect the error before resuming with --from %s.\n" "$CURRENT_PHASE" "$rc" "$resume" >&2; exit "$rc"' ERR

k() { kubectl --context "$CONTEXT" "$@"; }
h() { helm --kube-context "$CONTEXT" "$@"; }
exists() {
  local args=(get "$1" "$2" --ignore-not-found -o name)
  [[ -z "${3:-}" ]] || args+=(-n "$3")
  [[ -n "$(k "${args[@]}")" ]]
}
wait_created() { k wait --for=create "$1/$2" -n "$3" --timeout=5m; }
wait_deploy() { wait_created deployment "$1" "$2"; k rollout status "deployment/$1" -n "$2" --timeout=10m; }
ensure_namespace() {
  k create namespace "$1" --dry-run=client -o yaml | k apply -f -
}
ensure_release() {
  local release=$1 namespace=$2 chart=$3 status
  shift 3
  status=$(h list -n "$namespace" --all -o json | jq -r --arg name "$release" '.[] | select(.name==$name) | .status')
  case "$status" in
    deployed) log "Reusing deployed release $namespace/$release; no upgrade performed." ;;
    pending-*) die "Helm release $namespace/$release is $status; resolve the pending operation first." ;;
    *)
      local manifest
      manifest=$(h template "$release" "$chart" -n "$namespace" "$@" --include-crds --post-renderer "$RENDERER")
      verify_manifest_images "$manifest"
      h upgrade --install "$release" "$chart" -n "$namespace" "$@" --post-renderer "$RENDERER" --wait --timeout 25m ;;

  esac
}
check_identity() {
  [[ "$(k get namespace kube-system -o jsonpath='{.metadata.uid}')" == "$CLUSTER_UID" ]] || die 'Cluster UID changed.'
}
prepare_safe_args() {
  local canary_nodes
  canary_nodes=$(printf '%s\n' "${INSTALL_NODES[@]}" | python3 -c 'import json,sys; print(json.dumps(sys.stdin.read().splitlines()))')
  SAFE_HELM_ARGS=(
    --set-string "global.public_host=$PUBLIC_IP" --set-string "global.storage_class=$STORAGE_CLASS"
    --set-string "global.existing_cluster_name=$CLUSTER_ID" --set-string "global.installation_selector=$SELECTOR"
    --set-string "apiserver.image=$APISERVER_IMAGE" --set-string "resource_manager.image=$RESOURCE_MANAGER_IMAGE"
    --set-string "job_manager.image=$JOB_MANAGER_IMAGE" --set-string "webhooks.image=$WEBHOOKS_IMAGE"
    --set-string "resource_manager.addon_runner_image=$ADDON_RUNNER_IMAGE" --set-string "web.image=$WEB_IMAGE"
    --set-json "resource_manager.addon_canary_nodes=$canary_nodes"
    --set-string "primusbench.image=$PRIMUSBENCH_IMAGE"
    --set-string "primusbench.results.hostPath=$RESULTS_DIR"
    --set ssh.enable=true --set ssh.generate_secret=true
  )

}
prepare_robust_args() {
  ROBUST_HELM_ARGS=(
    --set-string "global.storageClass=$STORAGE_CLASS" --set-string "global.clusterName=$CLUSTER_ID"
    --set-string "telemetry-gateway.alerts.clusterName=$CLUSTER_ID"
    --set-string "container-event-exporter.config.clusterName=$CLUSTER_ID"
    --set-string "log-alert-evaluator.config.clusterName=$CLUSTER_ID"
    --set-json "logs.opensearch.nodePools=$OPENSEARCH_POOLS"
  )
}

remote() {
  local node=$1 quoted
  shift
  printf -v quoted '%q ' "$@"
  ssh "${SSH_ARGS[@]}" "$SSH_USER@${SSH_HOSTS[$node]}" "bash -s -- $quoted"
}
image_management_enabled() { [[ -n "$IMAGE_ARCHIVE_DIR" ]]; }

prepare_image_archives() {
  if ! image_management_enabled; then
    IMAGE_ARCHIVES=()
    IMAGE_PLAN=""
    REQUIRED_IMAGES=()
    log 'IMAGE_ARCHIVE_DIR is unset/empty; skipping all image checks and imports, including Operator archives.'
    return 0
  fi
  [[ "$IMAGE_ARCHIVE_DIR" == /* && "$IMAGE_ARCHIVE_DIR" != *[[:space:]]* && "$IMAGE_ARCHIVE_DIR" != *"'"* && "$IMAGE_ARCHIVE_DIR" != *','* && "$IMAGE_ARCHIVE_DIR" != *'\'* ]] || die 'Use an absolute IMAGE_ARCHIVE_DIR without whitespace/quotes/comma/backslash.'
  [[ -d "$IMAGE_ARCHIVE_DIR" && -r "$IMAGE_ARCHIVE_DIR" ]] || die 'IMAGE_ARCHIVE_DIR is unreadable.'
  local -a directories=("$IMAGE_ARCHIVE_DIR")
  if [[ -n "$RELEASE_IMAGE_ARCHIVE_DIR" && "$RELEASE_IMAGE_ARCHIVE_DIR" != "$IMAGE_ARCHIVE_DIR" ]]; then
    [[ "$RELEASE_IMAGE_ARCHIVE_DIR" == /* && "$RELEASE_IMAGE_ARCHIVE_DIR" != *[[:space:]]* && "$RELEASE_IMAGE_ARCHIVE_DIR" != *"'"* && "$RELEASE_IMAGE_ARCHIVE_DIR" != *','* && "$RELEASE_IMAGE_ARCHIVE_DIR" != *'\'* ]] || die 'Use an absolute RELEASE_IMAGE_ARCHIVE_DIR without whitespace/quotes/comma/backslash.'
    [[ -d "$RELEASE_IMAGE_ARCHIVE_DIR" && -r "$RELEASE_IMAGE_ARCHIVE_DIR" ]] || die 'RELEASE_IMAGE_ARCHIVE_DIR is unreadable.'
    directories+=("$RELEASE_IMAGE_ARCHIVE_DIR")
  fi
  if ((${#IMAGE_ARCHIVES[@]} == 0)); then
    mapfile -d '' -t IMAGE_ARCHIVES < <(find "${directories[@]}" -maxdepth 1 -type f \( -name '*.tar' -o -name '*.tar.gz' -o -name '*.tgz' \) -print0 | sort -z)
  fi
}

verify_image_refs() {
  image_management_enabled || return 0
  local node
  (($# > 0)) || return 0
  for node in "${INSTALL_NODES[@]}"; do
    remote "$node" "${NODE_RUNTIMES[$node]}" "$CRI_ENDPOINT" "$DOCKER_BIN" "$CRICTL_BIN" "$@" <<'REMOTE'
set -euo pipefail
runtime=$1; endpoint=$2; docker=$3; crictl=$4; shift 4
for image in "$@"; do
  if [[ "$runtime" == docker ]]; then
    "$docker" image inspect "$image" >/dev/null || { printf 'Missing image on %s: %s\n' "$(hostname)" "$image" >&2; exit 1; }
  else
    "$crictl" --runtime-endpoint "$endpoint" inspecti "$image" >/dev/null || { printf 'Missing CRI image on %s: %s\n' "$(hostname)" "$image" >&2; exit 1; }
  fi
done
REMOTE
  done
}
verify_manifest_images() {
  image_management_enabled || return 0
  local refs=() inventory
  inventory=$(printf '%s\n' "$1" | python3 "$RENDERER" images)
  [[ -z "$inventory" ]] || mapfile -t refs <<< "$inventory"
  verify_image_refs "${refs[@]}"
}
prepare_image_plan() {
  image_management_enabled || return 0
  IMAGE_PLAN=$(python3 "$IMAGE_HELPER" inventory "${IMAGE_ARCHIVES[@]}")
  REQUIRED_IMAGES=("$APISERVER_IMAGE" "$RESOURCE_MANAGER_IMAGE" "$JOB_MANAGER_IMAGE" "$WEBHOOKS_IMAGE" "$WEB_IMAGE" "$ADDON_RUNNER_IMAGE"
    "$AGENT_IMAGE" "$ANALYSIS_IMAGE" "$NOTIFICATION_IMAGE" "$PRIMUSBENCH_IMAGE" "$OPENSEARCH_IMAGE" "${EXTRA_IMAGES[@]}" "${OPERATOR_REQUIRED_IMAGES[@]}")
  local rendered inventory release namespace chart
  rendered=$(h template primus-safe "$SRC/SaFE/charts/primus-safe" -n primus-safe "${SAFE_HELM_ARGS[@]}" --include-crds --post-renderer "$RENDERER")
  inventory=$(printf '%s\n' "$rendered" | python3 "$RENDERER" images)
  while IFS= read -r ref; do [[ -z "$ref" ]] || REQUIRED_IMAGES+=("$ref"); done <<< "$inventory"
  while read -r release namespace chart; do
    if [[ "$release" == primus-robust ]]; then
      rendered=$(h template "$release" "$chart" -n "$namespace" "${ROBUST_HELM_ARGS[@]}" --include-crds --post-renderer "$RENDERER")
    else
      rendered=$(h template "$release" "$chart" -n "$namespace" --include-crds --post-renderer "$RENDERER")
    fi
    inventory=$(printf '%s\n' "$rendered" | python3 "$RENDERER" images)
    while IFS= read -r ref; do [[ -z "$ref" ]] || REQUIRED_IMAGES+=("$ref"); done <<< "$inventory"
  done <<CHARTS
primus-pgo primus-safe $SRC/SaFE/charts/primus-pgo
grafana-operator primus-safe $SRC/SaFE/charts/grafana-operator
primus-robust primus-robust $ROBUST_SRC
CHARTS
  local node
  # Every Node is checked before the first Node imports anything.
  for node in "${INSTALL_NODES[@]}"; do image_action "$node" check; done
}
image_action() {
  image_management_enabled || return 0
  local node=$1 mode=$2
  log "Image $mode on $node (${NODE_RUNTIMES[$node]})"
  remote "$node" "$IMAGE_HELPER" "$mode" "$IMAGE_PLAN" "${NODE_RUNTIMES[$node]}" "$CRI_ENDPOINT" "$DOCKER_BIN" "$CTR_BIN" "$CRICTL_BIN" "${REQUIRED_IMAGES[@]}" <<'REMOTE'
set -euo pipefail
helper=$1; shift
python3 "$helper" "$@"
REMOTE
}
images() {
  if ! image_management_enabled; then
    log 'Skipping image phase: IMAGE_ARCHIVE_DIR is unset/empty.'
    return 0
  fi
  local node
  for node in "${INSTALL_NODES[@]}"; do image_action "$node" load; done
  verify_image_refs "$APISERVER_IMAGE" "$RESOURCE_MANAGER_IMAGE" "$JOB_MANAGER_IMAGE" "$WEBHOOKS_IMAGE" "$WEB_IMAGE" "$ADDON_RUNNER_IMAGE" \
    "$AGENT_IMAGE" "$ANALYSIS_IMAGE" "$NOTIFICATION_IMAGE" "$PRIMUSBENCH_IMAGE" "$OPENSEARCH_IMAGE" "${EXTRA_IMAGES[@]}" "${OPERATOR_REQUIRED_IMAGES[@]}"
  local chart release namespace rendered
  while read -r release namespace chart; do
    if [[ "$release" == primus-robust ]]; then
      rendered=$(h template "$release" "$chart" -n "$namespace" "${ROBUST_HELM_ARGS[@]}" --include-crds --post-renderer "$RENDERER")
    else
      rendered=$(h template "$release" "$chart" -n "$namespace" --include-crds --post-renderer "$RENDERER")
    fi
    verify_manifest_images "$rendered"
  done <<CHARTS
primus-pgo primus-safe $SRC/SaFE/charts/primus-pgo
grafana-operator primus-safe $SRC/SaFE/charts/grafana-operator
primus-robust primus-robust $ROBUST_SRC
CHARTS
  if [[ "$SKIP_DEVICES" != true ]]; then verify_manifest_images "$(cat "$ROBUST_SRC/deploy/hygon-devices.yaml")"; fi
}
prepare_catalog_args() {
  # node_agent.nhc_interval_minutes 继承 catalog/values.yaml，部署页面可覆盖。
  local values
  values=$(python3 - "$SELECTOR" "$AGENT_RUNTIME_ROOT" "$AGENT_IMAGE" "$ANALYSIS_IMAGE" "$NOTIFICATION_IMAGE" "$NOTIFICATION_WEB_BASE_URL" "$PUBLIC_IP" <<'PY'
import sys,json
from urllib.parse import urlsplit
selector,root,agent,analysis,notification,web_base_url,public_host=sys.argv[1:]
web_base_url=(web_base_url or 'http://'+public_host+':32494').rstrip('/')
url=urlsplit(web_base_url)
try:
    valid_port=url.port
except ValueError:
    sys.exit('NOTIFICATION_WEB_BASE_URL has an invalid port')
if url.scheme not in ('http','https') or not url.hostname or url.username is not None or url.password is not None or url.query or url.fragment or any(c.isspace() for c in web_base_url):
    sys.exit('NOTIFICATION_WEB_BASE_URL must be an http(s) site URL without credentials, query or fragment')
key,value=selector.split('=',1)
def image(ref):
    assert '@' not in ref and ':' in ref.rsplit('/',1)[-1], 'Use a tagged image for the UI training components'
    repo,tag=ref.rsplit(':',1)
    return {'repository':repo,'tag':tag,'pullPolicy':'IfNotPresent'}
print(json.dumps({'nodeAgent':{'node_agent':{'node_selector':{key:value},'image_reference':agent,'image':agent,
 'state_root':root+'/state','log_root':root+'/state','journal_root':root+'/journal'},
 'installer':{'selector':selector,'runtimeRoot':root}},
 'trainingAnalysis':{'image':image(analysis),'nodeSelector':{key:value}},
 'trainingNotification':{'image':image(notification),'nodeSelector':{key:value},'webBaseURL':web_base_url}}))
PY
)
  # Structured Helm arguments; no generated .install/values/credential file.
  CATALOG_HELM_ARGS=(
    --set-json "nodeAgent=$(jq -c .nodeAgent <<< "$values")"
    --set-json "trainingAnalysis=$(jq -c .trainingAnalysis <<< "$values")"
    --set-json "trainingNotification=$(jq -c .trainingNotification <<< "$values")"
  )

}

addons() {
  ensure_release primus-safe-platform-addons primus-safe "$SRC/SaFE/addons/catalog" "${CATALOG_HELM_ARGS[@]}"
  # Existing template status caches must track the current explicit defaults.
  python3 - kubectl --context "$CONTEXT" <<'REFRESH_BUILTIN_VALUES'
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
}

resolve_opensearch_replicas() {
  local selected_count=$1
  if [[ "$OPENSEARCH_REPLICAS" == auto ]]; then
    OPENSEARCH_REPLICAS=$selected_count
    ((OPENSEARCH_REPLICAS <= 3)) || OPENSEARCH_REPLICAS=3
  fi
  [[ "$OPENSEARCH_REPLICAS" =~ ^[1-9][0-9]*$ ]] || die 'OPENSEARCH_REPLICAS must be auto or a positive integer.'
  ((selected_count >= OPENSEARCH_REPLICAS)) || die 'This one-Pod-per-Node installation profile requires OpenSearch replicas <= selected Nodes.'
  if ((OPENSEARCH_REPLICAS < 3)); then
    log "OpenSearch replicas=$OPENSEARCH_REPLICAS: installation is allowed; this is not a 3-manager fault-tolerant deployment."
  fi
}


operator_read() {
  local component=$1 namespace deployment release
  case "$component" in
    training) namespace=$TRAINING_OPERATOR_NAMESPACE; deployment=$TRAINING_OPERATOR_DEPLOYMENT; release=training-operator ;;
    kuberay) namespace=$KUBERAY_NAMESPACE; deployment=$KUBERAY_DEPLOYMENT; release=$KUBERAY_RELEASE ;;
    *) die "Unknown Operator: $component" ;;
  esac
  python3 "$OPERATOR_HELPER" inspect --context "$CONTEXT" --component "$component" \
    --namespace "$namespace" --deployment "$deployment" --release "$release"
}
operator_path() {
  [[ "$1" == /* && "$1" != *[[:space:]]* && "$1" != *"'"* && "$1" != *','* && "$1" != *'\'* ]] || \
    die "Operator paths must be absolute without spaces/quotes/comma/backslash: $1"
}
operator_archive() {
  image_management_enabled || return 0
  local path=$1 existing
  [[ -n "$path" ]] || return 0
  operator_path "$path"
  [[ -f "$path" && -r "$path" ]] || die "Unreadable Operator image archive: $path (set its archive variable to empty to use cached/general images only)"
  for existing in "${IMAGE_ARCHIVES[@]}"; do [[ "$existing" != "$path" ]] || return 0; done
  IMAGE_ARCHIVES+=("$path")
}
render_training_operator() {
  kubectl kustomize "$TRAINING_OPERATOR_OVERLAY" |
    python3 "$OPERATOR_HELPER" render-training --image "$TRAINING_OPERATOR_IMAGE" \
      --selector "$SELECTOR" --namespace "$TRAINING_OPERATOR_NAMESPACE" \
      --deployment "$TRAINING_OPERATOR_DEPLOYMENT"
}
prepare_kuberay_args() {
  [[ "$KUBERAY_IMAGE" != *@* && "${KUBERAY_IMAGE##*/}" == *:* && -n "${KUBERAY_IMAGE##*:}" ]] || \
    die 'KUBERAY_IMAGE must have an explicit tag; this 1.4.2 Chart constructs repository:tag.'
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
}
operator_manifest_images() {
  local manifest=$1 ref inventory
  inventory=$(printf '%s\n' "$manifest" | python3 "$RENDERER" images)
  while IFS= read -r ref; do
    [[ -z "$ref" ]] || OPERATOR_REQUIRED_IMAGES+=("$ref")
  done <<< "$inventory"
}
prepare_operators() {
  local component plan state reason meta
  for component in "$TRAINING_OPERATOR_NAMESPACE" "$TRAINING_OPERATOR_DEPLOYMENT" "$KUBERAY_NAMESPACE" "$KUBERAY_DEPLOYMENT" "$KUBERAY_RELEASE"; do
    [[ ${#component} -le 63 && "$component" =~ ^[a-z0-9]([-a-z0-9]*[a-z0-9])?$ ]] || die "Invalid Operator namespace/name: $component"
  done
  ((${#KUBERAY_RELEASE} <= 53)) || die 'KUBERAY_RELEASE must be at most 53 characters.'
  TRAINING_OPERATOR_PLAN=$(operator_read training)
  KUBERAY_PLAN=$(operator_read kuberay)
  for component in training kuberay; do
    if [[ "$component" == training ]]; then plan=$TRAINING_OPERATOR_PLAN; else plan=$KUBERAY_PLAN; fi
    state=$(jq -er .state <<< "$plan"); reason=$(jq -er .reason <<< "$plan")
    case "$state" in
      healthy) log "Reuse healthy $component Operator $(jq -r '.namespace+"/"+.deployment' <<< "$plan"); no upgrade/configuration change." ;;
      absent) log "Plan: install missing $component Operator from local source/Chart." ;;
      *) die "$component Operator requires review: $reason" ;;
    esac
  done
  if [[ "$(jq -r .state <<< "$TRAINING_OPERATOR_PLAN")" == absent ]]; then
    operator_path "$TRAINING_OPERATOR_SRC"; operator_path "$TRAINING_OPERATOR_OVERLAY"
    [[ -d "$TRAINING_OPERATOR_SRC" && -r "$TRAINING_OPERATOR_OVERLAY/kustomization.yaml" ]] || \
      die 'Set TRAINING_OPERATOR_SRC/TRAINING_OPERATOR_OVERLAY to the delivered v1 standalone source.'
    [[ -n "$TRAINING_OPERATOR_IMAGE" && "$TRAINING_OPERATOR_IMAGE" != *[[:space:]]* ]] || die 'Invalid TRAINING_OPERATOR_IMAGE.'
    TRAINING_OPERATOR_MANIFEST=$(render_training_operator)
    operator_manifest_images "$TRAINING_OPERATOR_MANIFEST"
    operator_archive "$TRAINING_OPERATOR_IMAGE_ARCHIVE"
  fi
  if [[ "$(jq -r .state <<< "$KUBERAY_PLAN")" == absent ]]; then
    operator_path "$KUBERAY_CHART"
    [[ -r "$KUBERAY_CHART" ]] || die 'Set KUBERAY_CHART to the delivered local 1.4.2 Chart directory or .tgz.'
    meta=$(h show chart "$KUBERAY_CHART" | python3 -c 'import json,sys,yaml; print(json.dumps(yaml.safe_load(sys.stdin)))')
    jq -e '.name=="kuberay-operator" and (.version|tostring)=="1.4.2"' <<< "$meta" >/dev/null || \
      die 'KUBERAY_CHART must be kuberay-operator version 1.4.2.'
    prepare_kuberay_args
    KUBERAY_MANIFEST=$(h template "$KUBERAY_RELEASE" "$KUBERAY_CHART" -n "$KUBERAY_NAMESPACE" \
      "${KUBERAY_HELM_ARGS[@]}" --include-crds --post-renderer "$RENDERER")
    printf '%s\n' "$KUBERAY_MANIFEST" | python3 -c 'import sys,yaml
ns,name=sys.argv[1:];docs=[d for d in yaml.safe_load_all(sys.stdin) if d]
ds=[d for d in docs if d.get("kind")=="Deployment"]
assert len(ds)==1 and ds[0]["metadata"]["name"]==name and ds[0]["metadata"].get("namespace",ns)==ns, "KubeRay Deployment identity mismatch"
assert {"rayjobs.ray.io","rayclusters.ray.io","rayservices.ray.io"}<={d["metadata"]["name"] for d in docs if d.get("kind")=="CustomResourceDefinition"}, "KubeRay Chart must include all three CRDs"' "$KUBERAY_NAMESPACE" "$KUBERAY_DEPLOYMENT"
    operator_manifest_images "$KUBERAY_MANIFEST"
    operator_archive "$KUBERAY_IMAGE_ARCHIVE"
  fi
}
apply_operator_crds() {
  local manifest=$1 crds names name
  crds=$(printf '%s\n' "$manifest" | python3 -c 'import sys,yaml; docs=[d for d in yaml.safe_load_all(sys.stdin) if d and d.get("kind")=="CustomResourceDefinition"]; assert docs; yaml.safe_dump_all(docs,sys.stdout,sort_keys=False)')
  names=$(printf '%s\n' "$crds" | python3 -c 'import sys,yaml; print("\n".join(d["metadata"]["name"] for d in yaml.safe_load_all(sys.stdin)))')
  # No force-conflicts, CRD deletion, Helm adoption or finalizer removal.
  printf '%s\n' "$crds" | k apply --server-side --field-manager=primus-safe-bootstrap-operators -f -
  while IFS= read -r name; do k wait "crd/$name" --for=condition=Established --timeout=3m; done <<< "$names"
}
wait_operator_ready() {
  local component=$1 deadline plan
  deadline=$((SECONDS + OPERATOR_WAIT_SECONDS))
  while ((SECONDS < deadline)); do
    plan=$(operator_read "$component")
    if [[ "$(jq -r .state <<< "$plan")" == healthy ]]; then
      log "$component Operator verified: $(jq -r '.namespace+"/"+.deployment' <<< "$plan")."
      return 0
    fi
    log "$component Operator waiting: $(jq -r .reason <<< "$plan")"
    sleep 5
  done
  die "$component Operator did not pass API/controller/Webhook checks within $OPERATOR_WAIT_SECONDS seconds. Inspect its Pods and logs; resources were preserved."
}
operators() {
  local component plan old_plan manifest namespace
  for component in training kuberay; do
    # Recheck immediately before any write, including resumed installations.
    plan=$(operator_read "$component")
    case "$(jq -r .state <<< "$plan")" in
      healthy) log "Skipping healthy $component Operator; existing configuration preserved."; continue ;;
      absent) ;;
      *) die "$component Operator changed or is incomplete: $(jq -r .reason <<< "$plan")" ;;
    esac
    if [[ "$component" == training ]]; then
      old_plan=$TRAINING_OPERATOR_PLAN; manifest=$TRAINING_OPERATOR_MANIFEST; namespace=$TRAINING_OPERATOR_NAMESPACE
    else
      old_plan=$KUBERAY_PLAN; manifest=$KUBERAY_MANIFEST; namespace=$KUBERAY_NAMESPACE
    fi
    [[ "$(jq -r .state <<< "$old_plan")" == absent && -n "$manifest" ]] || \
      die "$component Operator disappeared after preflight. Rerun to prepare its source/images; no automatic replacement."
    verify_manifest_images "$manifest"
    # Fresh installs must work when the Operator namespace does not exist.
    ensure_namespace "$namespace"
    k wait "namespace/$namespace" --for=jsonpath='{.status.phase}'=Active --timeout=1m
    apply_operator_crds "$manifest"
    if [[ "$component" == training ]]; then
      printf '%s\n' "$manifest" | python3 -c 'import sys,yaml; yaml.safe_dump_all([d for d in yaml.safe_load_all(sys.stdin) if d and d.get("kind")!="CustomResourceDefinition"],sys.stdout,sort_keys=False)' |
        k apply --server-side --field-manager=primus-safe-bootstrap-operators -f -
      wait_deploy "$TRAINING_OPERATOR_DEPLOYMENT" "$TRAINING_OPERATOR_NAMESPACE"
    else
      # Fresh install only: never upgrade/adopt an existing release implicitly.
      h install "$KUBERAY_RELEASE" "$KUBERAY_CHART" -n "$KUBERAY_NAMESPACE" \
        "${KUBERAY_HELM_ARGS[@]}" --post-renderer "$RENDERER" --wait --timeout "${OPERATOR_WAIT_SECONDS}s"
    fi
    wait_operator_ready "$component"
  done
}
verify_operators() {
  local component plan
  for component in training kuberay; do
    plan=$(operator_read "$component")
    [[ "$(jq -r .state <<< "$plan")" == healthy ]] || \
      die "$component Operator final verification failed: $(jq -r .reason <<< "$plan")"
  done
}

check_primusbench_paths() {
  local file
  [[ "$PRIMUSBENCH_SRC" == /* ]] || die 'PRIMUSBENCH_SRC must be an absolute path.'
  for file in hcu/run.sh hcu/runner.py hcu/entrypoint.py hcu/thresholds.json; do
    [[ -f "$PRIMUSBENCH_SRC/$file" && -r "$PRIMUSBENCH_SRC/$file" ]] || die "Missing PrimusBench hardware source: $PRIMUSBENCH_SRC/$file"
  done
}

preflight() {
  local tool path node name mapping host runtime manage_images=false
  for name in SRC ROBUST_SRC ANALYSIS_SRC NOTIFICATION_SRC PRIMUSBENCH_SRC SHARED_ROOT NODE_FILE STORAGE_CLASS SSH_USER; do
    [[ -n "${!name}" ]] || die "Fill SITE CONFIG: $name is required."
  done
  for path in "$SRC" "$ROBUST_SRC" "$ANALYSIS_SRC" "$NOTIFICATION_SRC" "$PRIMUSBENCH_SRC" "$SHARED_ROOT" "$RESULTS_DIR" "$AGENT_RUNTIME_ROOT" "$NODE_FILE"; do
    [[ "$path" == /* && "$path" != *[[:space:]]* && "$path" != *"'"* && "$path" != *$'\n'* && "$path" != *','* && "$path" != *'\'* ]] || die "Use an absolute path without quotes/newlines/comma/backslash: $path"
  done
  python3 - "$AGENT_RUNTIME_ROOT" <<'PY' || die "Invalid AGENT_RUNTIME_ROOT: $AGENT_RUNTIME_ROOT. Set it to a dedicated absolute path under /public, /mnt or /srv ending in /node-agent, e.g. /public/primus-safe-runtime/node-agent."
import os
import sys

path = sys.argv[1]
valid = os.path.normpath(path) == path and path.endswith('/node-agent') and path.startswith(('/public/', '/mnt/', '/srv/'))
sys.exit(0 if valid else 1)
PY
  [[ -x "$RENDERER" ]] || die "Missing executable source helper: $RENDERER"
  [[ -r "$OPENSEARCH_HELPER" && -r "$DATABASE_HELPER" && -r "$OPERATOR_HELPER" ]] || die 'Missing OpenSearch/database/Operator source helper.'
  if image_management_enabled; then
    manage_images=true
    [[ -r "$IMAGE_HELPER" ]] || die 'Missing image source helper.'
  fi
  [[ "$OPENSEARCH_WAIT_SECONDS" =~ ^[1-9][0-9]*$ ]] || die 'OPENSEARCH_WAIT_SECONDS must be positive.'
  for tool in kubectl helm jq openssl python3 curl ssh ssh-agent ssh-add sha256sum find sort base64; do
    command -v "$tool" >/dev/null || die "Missing prerequisite command: $tool"
  done
  python3 -c 'import yaml' || die 'Python3/PyYAML is required.'
  python3 "$DATABASE_HELPER" check-source
  CONTEXT=${KUBE_CONTEXT:-$(kubectl config current-context)}
  [[ -n "$CONTEXT" ]] || die 'No current kubeconfig context.'
  [[ "$SKIP_DEVICES" == true ]] || check_legacy_devices
  local kube_version
  [[ -z "$RELEASE_IMAGE_ARCHIVE_DIR" || -n "$IMAGE_ARCHIVE_DIR" ]] || die 'Set IMAGE_ARCHIVE_DIR alongside RELEASE_IMAGE_ARCHIVE_DIR.'
  kube_version=$(k version -o json | jq -er '.serverVersion | [.major, (.minor | capture("^(?<number>[0-9]+)").number)] | join(".")')
  [[ "${kube_version%%.*}" -gt 1 || ( "${kube_version%%.*}" -eq 1 && "${kube_version#*.}" -ge 30 ) ]] || die "Kubernetes 1.30 or later is required for the scoped OpenSearch Job admission rule (server: $kube_version)."
  CLUSTER_UID=$(k get namespace kube-system -o jsonpath='{.metadata.uid}')
  for path in "$SRC/SaFE/charts/primus-safe" "$SRC/SaFE/charts/primus-safe-cr" \
      "$ROBUST_SRC/charts" "$ANALYSIS_SRC/charts/training-analysis" \
      "$NOTIFICATION_SRC/charts/training-notification" "$PRIMUSBENCH_SRC" "$SRC/SaFE/addons/catalog" "$SRC/SaFE/node-agent/charts/node-agent"; do
    [[ -d "$path" ]] || die "Missing source directory: $path"
  done
  export INSTALL_SELECTOR="$SELECTOR" INSTALL_RESULTS="$RESULTS_DIR"
  INSTALL_OLD_RESULTS=$(python3 "$RENDERER" yaml-value "$SRC/SaFE/charts/primus-safe/values.yaml" primusbench.results.hostPath)
  INSTALL_PGO_IMAGES=$(python3 "$RENDERER" yaml-value "$SRC/SaFE/charts/primus-pgo/values.yaml" relatedImages)
  export INSTALL_OLD_RESULTS INSTALL_PGO_IMAGES
  check_primusbench_paths
  for path in "$SHARED_ROOT" "$SRC" "$ROBUST_SRC" "$ANALYSIS_SRC" "$NOTIFICATION_SRC"; do
    [[ "$path" != *"'"* && "$path" != *$'\n'* ]] || die 'Paths must not contain single quotes or newlines.'
  done
  [[ "$SKIP_DEVICES" == true || -r "$ROBUST_SRC/deploy/hygon-devices.yaml" ]] || die 'Device deployment source is missing.'
  [[ -d "$SHARED_ROOT" && -w "$SHARED_ROOT" ]] || die 'SHARED_ROOT must be an existing writable shared directory.'
  for path in "$RESULTS_DIR" "$AGENT_RUNTIME_ROOT/state" "$AGENT_RUNTIME_ROOT/journal"; do
    [[ ! -L "$path" ]] || die "Runtime path must not be a symlink: $path"
    [[ ! -e "$path" || -d "$path" && -w "$path" ]] || die "Runtime directory is not writable: $path"
  done
  [[ "$CLUSTER_ID" =~ ^[a-z0-9]([-a-z0-9]*[a-z0-9])?$ ]] || die 'Invalid CLUSTER_ID.'
  [[ "$SSH_USER" =~ ^[a-zA-Z_][a-zA-Z0-9_-]*$ ]] || die 'Invalid SSH_USER.'
  [[ "$SELECTOR" =~ ^[a-zA-Z0-9./_-]+=[a-zA-Z0-9._-]+$ ]] || die 'SELECTOR must be one KEY=VALUE pair for the node-agent installer.'
  for name in customresourcedefinitions.apiextensions.k8s.io clusterroles.rbac.authorization.k8s.io mutatingwebhookconfigurations.admissionregistration.k8s.io namespaces; do
    [[ "$(k auth can-i create "$name" --all-namespaces)" == yes ]] || die "Insufficient Kubernetes permission: create $name"
  done
  [[ "$OPERATOR_WAIT_SECONDS" =~ ^[1-9][0-9]*$ ]] || die 'OPERATOR_WAIT_SECONDS must be positive.'
  k get storageclass "$STORAGE_CLASS" >/dev/null || die "StorageClass does not exist in $CONTEXT: $STORAGE_CLASS"
  local server
  server=$(k config view --minify -o jsonpath='{.clusters[0].cluster.server}')
  [[ -n "$server" && "$server" != *localhost* && "$server" != *127.0.0.1* && "$server" != *'[::1]'* ]] || die 'Kubeconfig server must be reachable from Pods; use a non-loopback API endpoint.'
  [[ -f "$NODE_FILE" && -r "$NODE_FILE" ]] || die "NODE_FILE is not a readable regular file: $NODE_FILE"
  local node_names
  node_names=$(python3 "$RENDERER" nodes-file "$NODE_FILE") || die 'Invalid NODE_FILE; see line-specific error above.'
  mapfile -t INSTALL_NODES <<< "$node_names"
  for node in "${INSTALL_NODES[@]}"; do SELECTED_NODES[$node]=1; done
  resolve_opensearch_replicas "${#INSTALL_NODES[@]}"
  [[ -n "$PRIMUSBENCH_IMAGE" ]] || PRIMUSBENCH_IMAGE=$(python3 "$RENDERER" yaml-value "$SRC/SaFE/charts/primus-safe/values.yaml" primusbench.image)
  local os_settings
  # Read Helm-coalesced values: version may exist only in the logs child Chart.
  os_settings=$(h template primus-robust "$ROBUST_SRC" -n primus-robust \
    --set-string "global.storageClass=$STORAGE_CLASS" \
    --show-only charts/logs/templates/opensearch.yaml |
    python3 "$RENDERER" opensearch-settings "$OPENSEARCH_REPLICAS")
  OPENSEARCH_IMAGE=$(jq -er .image <<< "$os_settings")
  OPENSEARCH_POOLS=$(jq -cer .pools <<< "$os_settings")
  prepare_robust_args
  prepare_catalog_args

  local selected_node_json
  selected_node_json=$(k get nodes "${INSTALL_NODES[@]}" -o json) || die 'NODE_FILE contains a node that cannot be read.'
  INSTALL_NODE_INFO=$(printf '%s\n' "$selected_node_json" | python3 "$RENDERER" node-profile "$SKIP_DEVICES") || die 'Check the selected installation nodes.'
  PUBLIC_IP=${PUBLIC_IP:-$(jq -er --arg first "${INSTALL_NODES[0]}" '.nodes[$first].ip' <<< "$INSTALL_NODE_INFO")}
  [[ "$SSH_PORT" =~ ^[0-9]+$ ]] && ((SSH_PORT > 0 && SSH_PORT < 65536)) || die 'Invalid SSH_PORT.'
  [[ "$SSH_BATCH_MODE" == yes || "$SSH_BATCH_MODE" == no ]] || die 'SSH_BATCH_MODE must be yes/no.'
  SSH_ARGS=(-p "$SSH_PORT" -o "BatchMode=$SSH_BATCH_MODE")
  [[ -z "$SSH_IDENTITY_FILE" ]] || { [[ -r "$SSH_IDENTITY_FILE" ]] || die 'SSH_IDENTITY_FILE is unreadable.'; SSH_ARGS+=(-i "$SSH_IDENTITY_FILE"); }
  for node in "${INSTALL_NODES[@]}"; do
    SSH_HOSTS[$node]=$(jq -er --arg node "$node" '.nodes[$node].ip' <<< "$INSTALL_NODE_INFO")
    runtime=$(jq -er --arg node "$node" '.nodes[$node].runtime' <<< "$INSTALL_NODE_INFO")
    if image_management_enabled; then
      case "$runtime" in docker://*) NODE_RUNTIMES[$node]=docker ;; containerd://*) NODE_RUNTIMES[$node]=containerd ;; *) die "Unsupported runtime on $node: $runtime" ;; esac
    else
      NODE_RUNTIMES[$node]=unmanaged
    fi
  done
  for mapping in $NODE_SSH_HOSTS; do
    [[ "$mapping" == *=* ]] || die 'NODE_SSH_HOSTS must contain NODE=HOST entries.'
    node=${mapping%%=*}; host=${mapping#*=}
    [[ -n "${SSH_HOSTS[$node]:-}" && "$host" =~ ^[a-zA-Z0-9_.:-]+$ && "$host" != -* ]] || die "Invalid SSH node mapping: $mapping"
    SSH_HOSTS[$node]=$host
  done
  # Dedicated label must not already include nodes outside this installation.
  while IFS= read -r node; do
    [[ -n "${SELECTED_NODES[$node]:-}" ]] || die "SELECTOR matches an unselected node: $node"
  done < <(k get nodes -l "$SELECTOR" -o json | jq -r '.items[].metadata.name')
  prepare_image_archives
  log "Addon Runner image: $ADDON_RUNNER_IMAGE"
  # Operator inspection and rendering are read-only, even on a bare cluster.
  prepare_operators
  # An empty archive directory is allowed when all required images are cached.
  for path in "${IMAGE_ARCHIVES[@]}"; do [[ "$path" == /* && -f "$path" && -r "$path" ]] || die "Unreadable image archive: $path"; done
  for node in "${INSTALL_NODES[@]}"; do
    log "Checking SSH/shared files (image runtime checks=$manage_images) on $node (${SSH_HOSTS[$node]}, ${NODE_RUNTIMES[$node]})"
    remote "$node" "${NODE_RUNTIMES[$node]}" "$CRI_ENDPOINT" "$DOCKER_BIN" "$CTR_BIN" "$CRICTL_BIN" "$manage_images" "$SRC" "$ROBUST_SRC" "$ANALYSIS_SRC" "$NOTIFICATION_SRC" "$SHARED_ROOT" "${IMAGE_ARCHIVES[@]}" <<'REMOTE'
set -euo pipefail
runtime=$1; endpoint=$2; docker=$3; ctr=$4; crictl=$5; manage_images=$6; shift 6
command -v python3 >/dev/null
for path in "$@"; do test -r "$path" || { printf 'Not shared/readable: %s\n' "$path" >&2; exit 1; }; done
[[ "$manage_images" == true ]] || exit 0
if [[ "$runtime" == docker ]]; then
  command -v "$docker" >/dev/null
  options=$("$docker" info --format '{{json .SecurityOptions}}')
  [[ "$options" != *rootless* ]] || { echo 'Rootless Docker cannot prove kubelet image availability.' >&2; exit 1; }
else
  [[ -n "$endpoint" ]] || { echo 'Set CRI_ENDPOINT for containerd nodes.' >&2; exit 1; }
  command -v "$ctr" >/dev/null; command -v "$crictl" >/dev/null
  "$ctr" --address "${endpoint#unix://}" --namespace k8s.io images list >/dev/null
  "$crictl" --runtime-endpoint "$endpoint" info >/dev/null
fi
REMOTE
    log "SSH/shared files check passed on $node"
  done
  log "Checking Helm ownership and rendering installation charts"
  first=${INSTALL_NODES[0]}
  PUBLIC_IP=${PUBLIC_IP:-$(k get node "$first" -o json | jq -er '[.status.addresses[]|select(.type=="InternalIP")|.address][0]')}
  [[ "$PUBLIC_IP" =~ ^[a-zA-Z0-9.-]+$ ]] || die 'PUBLIC_IP must be an IPv4 address or hostname.'
  prepare_safe_args
  # Do not steal an existing unrelated Helm release in platform namespaces.
  h list -A --all -o json | python3 -c '
import json,sys
allowed={"primus-safe":{"primus-safe","primus-safe-cr","primus-pgo","grafana-operator","training-analysis","node-agent","primus-safe-platform-addons"},"primus-robust":{"primus-robust"},"training-notification-system":{"training-notification"}}
for r in json.load(sys.stdin):
 if r["namespace"] in allowed and r["name"] not in allowed[r["namespace"]]:
  sys.exit("Unrelated Helm release in target namespace: "+r["namespace"]+"/"+r["name"])
'
  local chart
  for chart in "$SRC/SaFE/charts/primus-pgo" "$SRC/SaFE/charts/grafana-operator" \
      "$SRC/SaFE/charts/primus-safe" "$SRC/SaFE/charts/primus-safe-cr" \
      "$ROBUST_SRC" "$SRC/SaFE/addons/catalog" "$ANALYSIS_SRC/charts/training-analysis" "$NOTIFICATION_SRC/charts/training-notification"; do
    h lint "$chart" >/dev/null
  done
  # Render the actual installation arguments, not only default values.
  h template primus-safe "$SRC/SaFE/charts/primus-safe" -n primus-safe \
    "${SAFE_HELM_ARGS[@]}" --post-renderer "$RENDERER" |
    python3 -c 'import sys,yaml; docs=[d for d in yaml.load_all(sys.stdin,Loader=getattr(yaml,"CSafeLoader",yaml.SafeLoader)) if d]; assert any(d.get("metadata",{}).get("name")=="generate-ssh-secret" for d in docs)'
  local rendered
  rendered=$(h template primus-robust "$ROBUST_SRC" -n primus-robust "${ROBUST_HELM_ARGS[@]}" --post-renderer "$RENDERER")
  local os_actual
  os_actual=$(printf '%s\n' "$rendered" | python3 "$RENDERER" opensearch-settings "$OPENSEARCH_REPLICAS")
  [[ "$(jq -er .image <<< "$os_actual")" == "$OPENSEARCH_IMAGE" ]] || die 'OpenSearch preflight/image configuration mismatch.'
  # Parse the rendered operator images as well; do not print manifests/Secrets.
  printf '%s\n' "$rendered" | python3 "$RENDERER" images >/dev/null
  h template primus-safe-platform-addons "$SRC/SaFE/addons/catalog" -n primus-safe "${CATALOG_HELM_ARGS[@]}" >/dev/null
  prepare_image_plan
  log "Context=$CONTEXT clusterUID=$CLUSTER_UID"
  log "Node file=$NODE_FILE selected=${#INSTALL_NODES[@]}"
  log "Nodes=${INSTALL_NODES[*]} publicHost=$PUBLIC_IP StorageClass=$STORAGE_CLASS"
  log "PrimusBench hardware runtime: $PRIMUSBENCH_IMAGE"
  log "Page node-agent selector=$SELECTOR runtimeRoot=$AGENT_RUNTIME_ROOT"
  log "Image archives (${#IMAGE_ARCHIVES[@]}): ${IMAGE_ARCHIVES[*]}"
  log "OpenSearch image=$OPENSEARCH_IMAGE (resolved through Helm child defaults/root overrides)"
  log "Operator plan: training=$(jq -r .state <<< "$TRAINING_OPERATOR_PLAN") kuberay=$(jq -r .state <<< "$KUBERAY_PLAN")"
  log "Source: $SRC; Robust: $ROBUST_SRC; from=$FROM; OpenSearch replicas=$OPENSEARCH_REPLICAS"
  log 'Shared storage is reused. Existing deployed releases/credentials are preserved. No images are built.'
  if image_management_enabled; then
    log 'Image checks/imports enabled; matching image IDs skip imports; missing/different archives are loaded per target node.'
  else
    log 'Image checks/imports disabled; using existing node images without inspection.'
  fi
}

foundation() {
  if ! exists deployment cert-manager cert-manager; then
    if [[ "$CERT_MANAGER_CHART" == jetstack/* ]]; then
    h repo add jetstack https://charts.jetstack.io --force-update
    h repo update jetstack
    fi
    ensure_release cert-manager cert-manager "$CERT_MANAGER_CHART" --create-namespace --version v1.17.2 \
      --set crds.enabled=true --set startupapicheck.enabled=false
  fi
  wait_deploy cert-manager cert-manager
  wait_deploy cert-manager-cainjector cert-manager
  wait_deploy cert-manager-webhook cert-manager
  if ! exists ingressclass nginx ''; then
    if [[ "$INGRESS_CHART" == ingress-nginx/* ]]; then
    h repo add ingress-nginx https://kubernetes.github.io/ingress-nginx --force-update
    h repo update ingress-nginx
    fi
    ensure_release ingress-nginx ingress-nginx "$INGRESS_CHART" --create-namespace --version 4.12.0 \
      --set controller.kind=DaemonSet --set controller.hostNetwork=false \
      --set-string controller.image.registry="$INGRESS_IMAGE_REGISTRY" \
      --set-string controller.image.image="$INGRESS_IMAGE_NAME" \
      --set-string controller.image.tag="$INGRESS_IMAGE_TAG" --set-string controller.image.digest='' \
      --set controller.admissionWebhooks.enabled=false --set controller.service.type=NodePort \
      --set controller.service.nodePorts.http=31775 --set controller.service.externalTrafficPolicy=Cluster
  fi
  if ! exists deployment kube-scheduler-plugins kube-system; then
    if [[ "$SCHEDULER_CHART" == scheduler-plugins/* ]]; then
    h repo add scheduler-plugins https://scheduler-plugins.sigs.k8s.io --force-update
    h repo update scheduler-plugins
    fi
    ensure_release kube-scheduler-plugins kube-system "$SCHEDULER_CHART" --version 0.31.8 \
      --set-string scheduler.name=kube-scheduler-plugins --set-string controller.name=kube-scheduler-plugins-controller \
      --set-string scheduler.image="$SCHEDULER_IMAGE" \
      --set-string controller.image="$SCHEDULER_CONTROLLER_IMAGE"
  fi
}

nodes() {
  local installation_nodes
  installation_nodes=$(printf '%s\n' "${INSTALL_NODES[@]}" | python3 -c 'import json,sys; print(json.dumps(sys.stdin.read().splitlines()))')
  python3 "$SRC/SaFE/bootstrap/sync_installation_nodes.py" --context "$CONTEXT" --selector "$SELECTOR" --nodes-json "$installation_nodes"
  k label node "${INSTALL_NODES[@]}" hygon.com/hcu=true --overwrite
}

check_legacy_devices() {
  local legacy legacy_object
  for legacy in dcu-device-plugin dcu-exporter dcu-label-node; do
    legacy_object=$(k get daemonset "$legacy" -n kube-system --ignore-not-found -o name) ||
      die "Cannot verify legacy device DaemonSets in kube-system."
    [[ -z "$legacy_object" ]] ||
      die "Legacy device component still exists in kube-system; inspect the legacy DaemonSet inventory and migrate it before installing HCU components (exporter host port 16080 is shared)."
  done
}

devices() {
  if [[ "$SKIP_DEVICES" != true ]]; then
    check_legacy_devices
    python3 "$RENDERER" < "$ROBUST_SRC/deploy/hygon-devices.yaml" | k apply -f -
    k rollout status daemonset/hcu-device-plugin -n kube-system --timeout=10m
    k rollout status daemonset/hcu-exporter -n kube-system --timeout=10m
    k rollout status daemonset/hcu-label-node -n kube-system --timeout=10m
    k rollout status daemonset/rdma-shared-dp-ds -n kube-system --timeout=10m
  fi
}

validate_secret() {
  local ns=$1 name=$2 key=$3
  k get secret "$name" -n "$ns" -o json | jq -e --arg key "$key" '(.data[$key] // "" | length)>0' >/dev/null || die "Secret $ns/$name needs key $key"
}
secrets() {
  ensure_namespace primus-safe
  ensure_namespace primus-robust
  mkdir -p "$RESULTS_DIR"
  local runtime_dir
  for runtime_dir in "$AGENT_RUNTIME_ROOT/state" "$AGENT_RUNTIME_ROOT/journal"; do
    if [[ ! -d "$runtime_dir" ]]; then mkdir -p "$runtime_dir"; chmod 0755 "$runtime_dir"; fi
  done
  if ! exists secret primus-robust-logs-admin-password primus-robust; then
    local password="Aa1!$(openssl rand -hex 24)"
    k create secret generic primus-robust-logs-admin-password -n primus-robust \
      --from-literal=username=admin --from-literal=password="$password" >/dev/null
    unset password
  fi
  validate_secret primus-robust primus-robust-logs-admin-password username
  validate_secret primus-robust primus-robust-logs-admin-password password
  if ! exists secret primus-safe-image primus-safe; then
    k create secret generic primus-safe-image -n primus-safe \
      --type=kubernetes.io/dockerconfigjson --from-literal='.dockerconfigjson={"auths":{}}' >/dev/null
  fi
  # Generate the security index configuration BEFORE the OpenSearch CR is created.
  if ! exists secret primus-robust-logs-security-config primus-robust; then
    local hash_pod="primus-opensearch-password-hash-$(date +%s)" hash users
    cat <<YAML | k create -f -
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
    k wait "pod/$hash_pod" -n primus-robust --for=jsonpath='{.status.phase}'=Succeeded --timeout=5m
    hash=$(k logs "$hash_pod" -n primus-robust | awk '/^\$2[aby]\$/ {hash=$0} END {print hash}')
    [[ ${#hash} == 60 ]] || die "Hash generation failed; inspect Pod/$hash_pod."
    users=$(printf '_meta:\n  type: internalusers\n  config_version: 2\nadmin:\n  hash: "%s"\n  reserved: true\n  backend_roles: ["admin"]\n' "$hash")
    k create secret generic primus-robust-logs-security-config -n primus-robust \
      --from-literal=internal_users.yml="$users" >/dev/null
    unset hash users
    k delete pod "$hash_pod" -n primus-robust --wait=true
  fi
  validate_secret primus-robust primus-robust-logs-security-config internal_users.yml
}

ensure_builtin_addon_runner() {
  local current
  current=$(k get deployment primus-safe-resource-manager -n primus-safe -o json |
    python3 -c 'import json,sys; d=json.load(sys.stdin); c=next(c for c in d["spec"]["template"]["spec"]["containers"] if c["name"]=="primus-safe-resource-manager"); print(next((e.get("value", "") for e in c.get("env", []) if e["name"]=="PRIMUS_ADDON_RUNNER_IMAGE"), ""))')
  if [[ "$current" != "$ADDON_RUNNER_IMAGE" ]]; then
    log "Updating built-in addon runner reference to $ADDON_RUNNER_IMAGE."
    k set env deployment/primus-safe-resource-manager -n primus-safe \
      --containers=primus-safe-resource-manager "PRIMUS_ADDON_RUNNER_IMAGE=$ADDON_RUNNER_IMAGE"
    wait_deploy primus-safe-resource-manager primus-safe
  fi
}

ensure_node_agent_canary_rbac() {
  # A reused older RM must run the scope syncer before the bootstrap role is applied.
  local current scope_patch
  current=$(k get deployment primus-safe-resource-manager -n primus-safe -o json)
  scope_patch=$(python3 - "$RESOURCE_MANAGER_IMAGE" "$SELECTOR" "$current" <<'SCOPE_PATCH'
import json,sys
image,selector,raw=sys.argv[1:];d=json.loads(raw);c=next(x for x in d['spec']['template']['spec']['containers'] if x['name']=='primus-safe-resource-manager');sa=d['spec']['template']['spec'].get('serviceAccountName','primus-safe');expected={'PRIMUS_SAFE_INSTALLATION_SELECTOR':selector,'PRIMUS_SAFE_INSTALLATION_NAMESPACE':'primus-safe','PRIMUS_SAFE_INSTALLATION_RELEASE':'primus-safe','PRIMUS_SAFE_INSTALLATION_SERVICE_ACCOUNT':sa};live={x['name']:x.get('value') for x in c.get('env',[])}
if c['image']!=image or any(live.get(k)!=v for k,v in expected.items()):print(json.dumps({'spec':{'template':{'spec':{'containers':[{'name':c['name'],'image':image,'env':[{'name':k,'value':v} for k,v in expected.items()]}]}}}}))
SCOPE_PATCH
)
  if [[ -n "$scope_patch" ]]; then
    k patch deployment primus-safe-resource-manager -n primus-safe --type=strategic -p "$scope_patch"
    wait_deploy primus-safe-resource-manager primus-safe
  fi
  # Reconcile this narrow prerequisite even when the platform release is reused.
  # Empty startup role is populated with exact installation names by the RM
  # syncer; add/remove/replace nodes without maintaining a second allowlist.
  local manifest
  manifest=$(h template primus-safe "$SRC/SaFE/charts/primus-safe" -n primus-safe \
    "${SAFE_HELM_ARGS[@]}" --show-only templates/rbac/addon-node-status-canary.yaml)
  [[ -n "$manifest" ]] || die 'Node Agent canary RBAC rendered empty.'
  printf '%s\n' "$manifest" | k apply -f -
}

safe() {
  ensure_release primus-pgo primus-safe "$SRC/SaFE/charts/primus-pgo"
  ensure_release grafana-operator primus-safe "$SRC/SaFE/charts/grafana-operator"
  k wait crd/postgresclusters.postgres-operator.crunchydata.com crd/grafanas.grafana.integreatly.org --for=condition=Established --timeout=3m
  ensure_release primus-safe primus-safe "$SRC/SaFE/charts/primus-safe" "${SAFE_HELM_ARGS[@]}"
  ensure_builtin_addon_runner
  ensure_node_agent_canary_rbac
  k wait certificate/primus-safe-cert -n primus-safe --for=condition=Ready --timeout=5m
  local component
  for component in webhooks resource-manager job-manager apiserver web; do wait_deploy "primus-safe-$component" primus-safe; done
  validate_secret primus-safe primus-safe-ssh-proxy id_rsa
  validate_secret primus-safe primus-safe-ssh-proxy id_rsa.pub
  validate_secret primus-safe primus-safe-opensearch password
}

cluster() {
  local cpu memory hcu ephemeral node ip selected_node_json
  selected_node_json=$(k get nodes "${INSTALL_NODES[@]}" -o json)
  INSTALL_NODE_INFO=$(printf '%s\n' "$selected_node_json" | python3 "$RENDERER" node-profile true)
  cpu=$(jq -er .profile.cpu <<< "$INSTALL_NODE_INFO")
  memory=$(jq -er .profile.memory <<< "$INSTALL_NODE_INFO")
  hcu=$(jq -er .profile.hcu <<< "$INSTALL_NODE_INFO")
  ephemeral=$(jq -er .profile.ephemeral <<< "$INSTALL_NODE_INFO")
  ensure_release primus-safe-cr primus-safe "$SRC/SaFE/charts/primus-safe-cr" \
    --set-string global.storage_class="$STORAGE_CLASS" --set nodeFlavors.hygonHcu.enabled=true \
    --set-string nodeFlavors.hygonHcu.name="$CLUSTER_ID" --set-string nodeFlavors.hygonHcu.cpu.product='Hygon C86' \
    --set-string nodeFlavors.hygonHcu.cpu.quantity="$cpu" --set-string nodeFlavors.hygonHcu.memory="$memory" \
    --set-string nodeFlavors.hygonHcu.hcu.product=BW --set-string nodeFlavors.hygonHcu.hcu.quantity="$hcu" \
    --set-string nodeFlavors.hygonHcu.extendedResources.ephemeral-storage="$ephemeral"
  if ! exists secret "primus-safe-cluster-$CLUSTER_ID-kubeconfig" primus-safe; then
    k create secret generic "primus-safe-cluster-$CLUSTER_ID-kubeconfig" -n primus-safe \
      --from-file=config=<(k config view --minify --flatten --raw) >/dev/null
  fi
  if [[ -n "$(k get clusters.hygon.com "$CLUSTER_ID" --ignore-not-found -o name)" ]]; then
    k get clusters.hygon.com "$CLUSTER_ID" -o json | jq -e '.spec.managementMode=="Imported" and (.spec.importPolicy.manageAddons!=true)' >/dev/null || die 'Existing Cluster has incompatible management policy.'
  else
    cat <<YAML | k create -f -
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
  k wait "clusters.hygon.com/$CLUSTER_ID" --for=jsonpath='{.status.controlPlaneStatus.phase}'=Ready --timeout=10m
  for node in "${INSTALL_NODES[@]}"; do
    if [[ -n "$(k get nodes.hygon.com "$node" --ignore-not-found -o name)" ]]; then
      k get nodes.hygon.com "$node" -o json | jq -e --arg cluster "$CLUSTER_ID" '.spec.cluster==$cluster' >/dev/null || die "Node $node belongs to another SaFE Cluster."
      continue
    fi
    ip=$(k get node "$node" -o json | jq -er '[.status.addresses[]|select(.type=="InternalIP")|.address][0]')
    cat <<YAML | k create -f -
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
}

authorize_ssh() {
  [[ "$SKIP_SSH" != true ]] || { log 'SSH authorization skipped by request; benchmark host SSH has not been verified.'; return; }
  local node key
  key=$(k get secret primus-safe-ssh-proxy -n primus-safe -o jsonpath='{.data.id_rsa\.pub}' | base64 -d)
  for node in "${INSTALL_NODES[@]}"; do
    printf '%s\n' "$key" | ssh "${SSH_ARGS[@]}" "$SSH_USER@${SSH_HOSTS[$node]}" 'umask 077; mkdir -p ~/.ssh; touch ~/.ssh/authorized_keys; IFS= read -r key; grep -Fqx -- "$key" ~/.ssh/authorized_keys || printf "%s\n" "$key" >> ~/.ssh/authorized_keys; chmod 700 ~/.ssh; chmod 600 ~/.ssh/authorized_keys'
    ssh "${SSH_ARGS[@]}" "$SSH_USER@${SSH_HOSTS[$node]}" "test -w '$RESULTS_DIR'"
  done
  (
    eval "$(ssh-agent -s)" >/dev/null
    trap 'ssh-agent -k >/dev/null' EXIT
    k get secret primus-safe-ssh-proxy -n primus-safe -o jsonpath='{.data.id_rsa}' | base64 -d | ssh-add -
    for node in "${INSTALL_NODES[@]}"; do
      ssh -p "$SSH_PORT" -o IdentityFile=none -o BatchMode=yes -o PreferredAuthentications=publickey "$SSH_USER@${SSH_HOSTS[$node]}" hostname
    done
  )
}

check_opensearch_security_job_admission() {
  local probe result attempt
  # Kubernetes sends dry-run CREATE through admission without creating a Job.
  probe=$(python3 "$RENDERER" opensearch-job-probe)
  for ((attempt=0; attempt<12; attempt++)); do
    if result=$(printf '%s\n' "$probe" | k create --dry-run=server -f - -o json) &&
        jq -e --arg key "${SELECTOR%%=*}" --arg value "${SELECTOR#*=}" \
          '.spec.template.spec.nodeSelector[$key] == $value' <<< "$result" >/dev/null; then
      log "OpenSearch security Job admission verified for $SELECTOR"
      return 0
    fi
    sleep 5
  done
  die 'OpenSearch security Job admission is not ready. Verify the SaFE Webhooks image, TLS/CA injection and the primus-safe-opensearch-security-job configuration before resuming --from robust.'
}

retry_robust_crd_request() {
  local attempt status output errors input='' error_file
  if [[ "$1" == apply ]]; then
    input=$(cat)
  fi
  error_file=$(mktemp)
  for ((attempt=1; attempt<=3; attempt++)); do
    if output=$(k "$@" <<< "$input" 2>"$error_file"); then
      cat "$error_file" >&2
      rm -f -- "$error_file"
      [[ -z "$output" ]] || printf '%s\n' "$output"
      return 0
    else
      status=$?
    fi
    errors=$(cat "$error_file")
    printf '%s\n' "$errors" >&2
    if ((attempt == 3)) || ! [[ "$errors" =~ (i/o[[:space:]]timeout|TLS[[:space:]]handshake[[:space:]]timeout|connection[[:space:]]reset[[:space:]]by[[:space:]]peer|connection[[:space:]]refused) ]]; then
      rm -f -- "$error_file"
      return "$status"
    fi
    printf 'Kubernetes API connection failed, retrying CRD request (%s/3).\n' "$attempt" >&2
    sleep "$((attempt * 2))"
  done
}

robust() {
  local crds name live_crd
  validate_secret primus-robust primus-robust-logs-security-config internal_users.yml
  crds=$(h template primus-robust "$ROBUST_SRC" -n primus-robust \
    "${ROBUST_HELM_ARGS[@]}" --include-crds |
    python3 -c 'import sys,yaml; docs=[d for d in yaml.safe_load_all(sys.stdin) if d and d.get("kind")=="CustomResourceDefinition"]; assert docs; yaml.safe_dump_all(docs,sys.stdout,sort_keys=False)')
  # CRDs are shared API definitions: refuse to take ownership from another release.
  while IFS= read -r name; do
    live_crd=$(retry_robust_crd_request get crd "$name" --ignore-not-found -o json)
    if [[ -n "$live_crd" ]]; then
      jq -e '.metadata.annotations["meta.helm.sh/release-name"] == null or (.metadata.annotations["meta.helm.sh/release-name"]=="primus-robust" and .metadata.annotations["meta.helm.sh/release-namespace"]=="primus-robust")' <<< "$live_crd" >/dev/null || die "CRD $name is owned by another Helm release."
    fi
  done < <(printf '%s\n' "$crds" | python3 -c 'import sys,yaml; print("\n".join(d["metadata"]["name"] for d in yaml.safe_load_all(sys.stdin)))')
  retry_robust_crd_request apply --server-side -f - <<< "$crds"
  while IFS= read -r name; do
    retry_robust_crd_request label "crd/$name" app.kubernetes.io/managed-by=Helm --overwrite
    retry_robust_crd_request annotate "crd/$name" meta.helm.sh/release-name=primus-robust meta.helm.sh/release-namespace=primus-robust --overwrite
    retry_robust_crd_request wait "crd/$name" --for=condition=Established --timeout=3m
  done < <(printf '%s\n' "$crds" | python3 -c 'import sys,yaml; print("\n".join(d["metadata"]["name"] for d in yaml.safe_load_all(sys.stdin)))')
  local handoff_pid=""
  if ! exists opensearchcluster primus-robust-logs primus-robust; then
    check_opensearch_security_job_admission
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
  ensure_release primus-robust primus-robust "$ROBUST_SRC" "${ROBUST_HELM_ARGS[@]}"
  if [[ -n "$handoff_pid" ]]; then
    wait "$handoff_pid" || die 'OpenSearch startup handoff failed; inspect the detailed message and audit above.'
    trap - EXIT INT TERM
  fi
  wait_deploy opensearch-operator-controller-manager primus-robust
  wait_created statefulset primus-robust-logs-nodes primus-robust
  wait_created pod primus-robust-logs-nodes-0 primus-robust
  k wait pod/primus-robust-logs-nodes-0 -n primus-robust --for=condition=Ready --timeout=15m
  wait_created job primus-robust-logs-securityconfig-update primus-robust
  k wait job/primus-robust-logs-securityconfig-update -n primus-robust --for=condition=Complete --timeout=15m
  wait_deploy robust-analyzer primus-robust
  verify_robust_database initialize
  verify_opensearch
}

verify_robust_database() {
  python3 "$DATABASE_HELPER" "${1:-verify}" --context "$CONTEXT" \
    --cluster "$ROBUST_DB_CLUSTER" --database "$ROBUST_DB_NAME" --user "$ROBUST_DB_USER" \
    --audit-root "$OPENSEARCH_AUDIT_ROOT"
}
verify_opensearch() {
  python3 "$OPENSEARCH_HELPER" verify --context "$CONTEXT" --replicas "$OPENSEARCH_REPLICAS" \
    --audit-root "$OPENSEARCH_AUDIT_ROOT" --timeout "$OPENSEARCH_WAIT_SECONDS"
}

verify() {
  verify_operators
  verify_robust_database verify
  verify_opensearch
  k wait grafana/grafana -n primus-safe --for=condition=GrafanaReady=True --timeout=10m
  wait_deploy grafana-deployment primus-safe
  k get addontemplates.hygon.com node-agent.0.2.0 training-analysis.0.1.0 training-notification.0.1.0 >/dev/null
  curl --noproxy '*' --fail --silent --show-error --max-time 20 "http://$PUBLIC_IP:32494/lens/grafana/api/health"
  printf '\n'
  k get clusters.hygon.com,nodes.hygon.com -o wide
  h list -A
  python3 "$SCRIPT_DIR/verify-web-manuals.py" --context "$CONTEXT" \
    --manifest "$SRC/Web/apps/safe/src/pages/Manuals/user-manual-version.json"
  log "Installation checks completed. UI: http://$PUBLIC_IP:32494"
  log 'node-agent / training-analysis / training-notification are NOT installed by this script; deploy them from the Helm template page.'
  log 'Create workspaces in the UI with replica counts and shared volumes. Configure your own notification webhook.'
  log 'Validate actual training/logs/monitoring/TensorBoard/benchmark behavior before handing over production work.'
}

if [[ "$CHECK_PRIMUSBENCH_PATHS" == true ]]; then
  check_primusbench_paths
  printf 'PrimusBench hardware sources checked: %s\n' "$PRIMUSBENCH_SRC"
  exit 0
fi
if [[ "$CHECK_LEGACY_DEVICES" == true ]]; then
  CONTEXT=${KUBE_CONTEXT:-$(kubectl config current-context)}
  [[ -n "$CONTEXT" ]] || die 'No current kubeconfig context.'
  check_legacy_devices
  log 'No conflicting legacy device DaemonSets found.'
  exit 0
fi

preflight
if [[ "$DRY_RUN" == true ]]; then
  log "DRY RUN: phases=${PHASES[*]}; no images loaded or installation resources created (SSH follows your known_hosts policy)."
  exit 0
fi
if [[ "$ASSUME_YES" != true ]]; then
  printf '\nInstall/resume the displayed source profile in this Kubernetes context? [y/N] '
  read -r answer
  [[ "$answer" == y || "$answer" == Y ]] || exit 0
fi
CURRENT_PHASE=images
check_identity
images
CURRENT_PHASE=nodes
check_identity
nodes
CURRENT_PHASE=operators
check_identity
log "Phase: operators (required on every resume)"
operators
started=false
for CURRENT_PHASE in "${PHASES[@]}"; do
  [[ "$CURRENT_PHASE" != "$FROM" ]] || started=true
  [[ "$started" == true ]] || continue
  [[ "$CURRENT_PHASE" != images && "$CURRENT_PHASE" != nodes && "$CURRENT_PHASE" != operators ]] || continue
  check_identity
  log "Phase: $CURRENT_PHASE"
  case "$CURRENT_PHASE" in
    ssh) authorize_ssh ;;
    *) "$CURRENT_PHASE" ;;
  esac
done
