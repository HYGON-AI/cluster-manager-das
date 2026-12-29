### Job Manager 版本（2026-11-19）

当前使用 `primus-safe-job-manager:pending-hang-merged-20261119-v1`。镜像从本目录正式源码构建，同时包含 RayJob hang 处置、共享重试预算和 Pending 节点、taint 提示。升级时保留现有 Helm values，并只更新 Job Manager；发布校验会拒绝缺少 hang 或 Pending 能力的旧镜像。

> 2026-11-19 Hang + traceback 合并修复：安装默认镜像以 IMAGES-hang-loglinks-20261119-v1.json 为准。

### 首页统计与 Web 版本

Web 使用 `primus-safe-web:shanghai-notice-20261120-v1`。首页任务请求携带工作空间，统计请求转发给 `homepage-stats`；其他页面保持当前源码实现。升级时须同时保存 Helm 的 `web.image`，避免后续升级恢复旧版本。

首页统计服务使用 `primus-safe-homepage-stats:20261118-v1`，源码和独立安装步骤位于 `SaFE/homepage-stats/`。本次修复复用现有服务与数据库。新集群需要按该目录 README.txt 完成统计服务的独立安装；主 `install.sh` 不会自动安装它。只有导入镜像，不会创建服务或数据库。

node-agent、Training Analysis、Training Notification 仍仅准备页面模板，由用户在页面点击部署。
> 当前完整离线包位于 /public/home/zhaoyu/zhougf/final-images/primus-safe-811-v1.1.0。
> 旧的 -hang-loglinks 目录不包含当前首页和 Job Manager 修复，不作为当前安装入口。发布前执行正式 training-analysis 目录中的 make verify-release-images，同时检查 hang 和 Pending 提示能力。
> 当前生产阈值保持 1200 秒；验收任务由用户手工启动，不能将单元测试视为实际超时重试验收。

# Primus-SaFE 首次安装：逐步执行手册

适用于已具备 Kubernetes、Hygon 设备驱动和共享存储的环境。将源码与镜像包复制到现场后，按本手册各节依次执行，可完成与当前 `SaFE/bootstrap/install.sh` 相同的平台安装与验收，并注册页面部署模板。

## 用安装脚本安装

本版提供 `primus-safe-811-v1.1.0.tar`（Linux x86-64）。一份归档包含 Primus-SaFE、训练控制器和相关组件镜像，各镜像沿用安装配置中的标签。下载地址填在下方示例中。训练任务使用的镜像、模型和数据由用户准备。

按第 1 节填写 `SHARED_ROOT`、`NODE_FILE`、`STORAGE_CLASS`。安装使用当前 kubeconfig context，可用 `KUBE_CONTEXT` 指定。下面两种镜像导入方式任选一种。示例中的路径和 StorageClass 换成现场值。

### 下载镜像包

在下面填入镜像包和校验文件所在的下载目录。网站支持断点续传时，下载中断后重新执行 `wget -c` 即可接着下载。

```bash
base_url='http://42.228.13.241:18000/others'  # 填写镜像包所在目录的下载地址
wget -c "$base_url/primus-safe-811-v1.1.0.tar" &&
wget -O primus-safe-811-v1.1.0.tar.sha256 "$base_url/primus-safe-811-v1.1.0.tar.sha256" &&
sha256sum -c primus-safe-811-v1.1.0.tar.sha256
```

### 方式一　先在节点上导入

下载并校验通过后，在 `NODE_FILE` 列出的每个 Docker 节点上执行一次。镜像包只需在导入时可读。

```bash
docker load -i primus-safe-811-v1.1.0.tar
```

然后在安装机运行以下命令。两个镜像目录参数都显式留空，安装脚本使用节点已有镜像，跳过镜像检查和导入。

```bash
SHARED_ROOT=/mnt/primus-safe-runtime \
NODE_FILE=/path/to/hostfile \
STORAGE_CLASS=your-storage-class \
PUBLIC_IP= \
IMAGE_ARCHIVE_DIR= RELEASE_IMAGE_ARCHIVE_DIR= \
bash /path/to/primus-safe/SaFE/bootstrap/install.sh --dry-run
```

### 方式二　让安装脚本导入

下载并校验通过后，把 `primus-safe-811-v1.1.0.tar` 放到单独的共享目录里，确认安装机和所有目标节点都能用同一个绝对路径读取。把**目录路径**填到 `IMAGE_ARCHIVE_DIR`，`RELEASE_IMAGE_ARCHIVE_DIR` 留空。脚本会检查各节点的镜像并按需导入。使用 containerd 时，还需填写实际的 `CRI_ENDPOINT`。

```bash
SHARED_ROOT=/mnt/primus-safe-runtime \
NODE_FILE=/path/to/hostfile \
STORAGE_CLASS=your-storage-class \
PUBLIC_IP= \
IMAGE_ARCHIVE_DIR=/mnt/primus-safe-811-images \
RELEASE_IMAGE_ARCHIVE_DIR= \
bash /path/to/primus-safe/SaFE/bootstrap/install.sh --dry-run
```

预检通过后，去掉 `--dry-run`，用同一组参数安装。自建镜像和依赖分开存放时，用 `RELEASE_IMAGE_ARCHIVE_DIR` 指定自建镜像目录。其他镜像引用见 [IMAGES.txt](IMAGES.txt)。

## 逐步手动安装

按下文各节依次执行。手动流程需填写镜像归档目录，在第 4 节核对并导入镜像。

**选择逐步安装时，所有命令在安装机的同一个 Bash 会话中按顺序执行。任何命令失败，先处理原因，再继续下一节。** 下文直接列出安装命令，不需要先定义安装函数，也不需要 source 或执行 `install.sh`。`${K[@]}`、`${H[@]}` 分别是固定 Kubernetes context 的 kubectl、Helm 命令数组。

源码内的 `install-images.py`、`install-operators.py`、`install-manifests.py`、`install-opensearch.py` 和 `install-database.py` 是随项目交付的辅助程序，用于镜像核对、清单渲染、OpenSearch 交接和数据库验收；本文直接展示如何调用它们。

本流程不安装 Kubernetes、不重配存储或主机驱动、不从历史备份恢复数据库和密钥。已有健康的训练控制器和已 deployed 的平台 Release 复用；发现半安装或 pending 状态时先处理，不强行接管。默认不重新安装设备插件，也不自动部署 node-agent、training-analysis、training-notification。

历史交付包 `/path/to/image-staging/primus-safe-hcu-remediation-20261102-v1.tar.gz` 包含 2026-11-02 的六个整改镜像，不包含本次新镜像。此前的镜像 ID 和验证记录保存在 `/path/to/code/job_record/hcu-migration-20261102/`。历史章节中的标签仅对应当次交付，当前默认值见第 1 节“高级配置与默认值”。

RayJob 详情中的「SaFE 调度次数」用于日志分组。「故障重试」单独显示 KubeRay 重试、SaFE 重试和剩余次数，沿用任务创建时的重试上限。该页面需要配套的 `primus-safe-apiserver:v1.0.1` 和 `primus-safe-web:shanghai-notice-20261120-v1`。离线安装前，把两个镜像归档放到镜像目录。已有部署按升级章节同时更新这两个镜像。使用 Helm 的 `--reuse-values` 时，显式传入 `apiserver.image` 和 `web.image`，覆盖旧 Release 保存的标签。

本手册主体用于首次安装。`install.sh` 复用已部署的 Helm Release，不会因为默认镜像变化就自动升级已有 Release；已有集群按第 19 节升级。


**2026-11-11 更新。** 开源版的 PrimusBench 提供健康、算力、网络和存储检查。在“创建基准测试”中选择 model，填写训练脚本路径和训练镜像。安装前按本文开头的镜像包说明准备镜像。

## 安装前下载源码

克隆发布仓库。脚本入口会根据脚本位置定位源码；逐步手动安装先进入包含 `SaFE`、`Web` 和 `3rdparty` 的 Primus-SaFE 源码根目录。安装无需初始化 `Megatron-LM-das` 或 `train-cookbook-das`。训练代码、模型、数据和框架依赖由用户随镜像或工作空间提供。

若安装在 `safe` 阶段报 `copy-opensearch-secret DeadlineExceeded`，先用 `kubectl -n primus-safe get events --sort-by=.lastTimestamp` 看 Hook Pod 的调度节点和拉取事件。离线安装时，Hook Job 使用 `global.installation_selector`，只会调度到已准备镜像的安装节点。确认镜像和节点标签后，沿用原配置执行 `bash install.sh --from safe` 续装。

OpenSearch Operator 创建 `primus-robust-logs-securityconfig-update` 时，SaFE Webhooks 会在 Job 模板中加入安装节点选择器。首次安装在创建 OpenSearchCluster 前，会通过 Kubernetes 服务端 dry-run 验证规则。Robust 准备 CRD 时遇到 API 连接超时会自动重试。所需 Webhooks 镜像为 `primus-safe-webhooks:v1.0.1`。Kubernetes 需为 1.30 或更新版本。SaFE 和 Robust 的 pgBackRest 备份 Job 也沿用同一安装节点范围。OpenSearch 初始化容器优先使用已加载的 BusyBox 镜像，离线镜像目录需包含该镜像。

**现有安装升级**。若希望已安装的集群也约束后续安全配置 Job，按第 19 节备份并升级主 Chart，传入原来的 `global.installation_selector` 和 `webhooks.image=primus-safe-webhooks:v1.0.1`。已有 Job 保留其原调度配置，Operator 新建 Job 时才使用准入规则。安装使用环境变量指定 `SHARED_ROOT` 时，卸载也传入同一个目录，例如 `bash SaFE/bootstrap/uninstall.sh --base /public/primus-safe-runtime`。

## 1. 填写现场参数

脚本入口需填写表中的三项必填参数。其余参数按现场情况设置，源码路径由脚本位置自动定位。
可修改 `install.sh` 顶部，或通过同名环境变量传入；`--help` 可查看用法。

| 参数 | 何时填写 | 填写内容与默认行为 |
| --- | --- | --- |
| `KUBE_CONTEXT` | 可选 | 默认使用当前 kubeconfig context |
| `SHARED_ROOT` | 必填 | 已挂载、安装账户可写的共享运行目录，各安装节点须以相同路径访问 |
| `NODE_FILE` | 必填 | 安装机上的节点清单文件，每行一个 Kubernetes Node 名，支持空行和 `#` 注释 |
| `STORAGE_CLASS` | 必填 | 集群中已有的 StorageClass 名称 |
| `PUBLIC_IP` | 可选，建议确认 | 浏览器可访问的入口 IPv4 或主机名，不含协议和端口；留空取首个节点的 InternalIP |
| `NOTIFICATION_WEB_BASE_URL` | 使用反向代理或端口映射时填写 | 浏览器访问平台的完整地址，含协议和端口。默认 `http://$PUBLIC_IP:32494`；本环境填 `http://42.228.13.157:40937` |
| `CLUSTER_ID` | 可选 | 平台内的集群标识，默认 `k8s` |
| `IMAGE_ARCHIVE_DIR` | 可选 | 脚本导入时填写归档所在目录。节点已加载镜像时，与 `RELEASE_IMAGE_ARCHIVE_DIR` 一起显式留空 |
| `RELEASE_IMAGE_ARCHIVE_DIR` | 可选 | 使用 811 单包时留空。自建镜像另存时填写，需同时设置 `IMAGE_ARCHIVE_DIR` |
| `SSH_USER` | 可选 | 安装机连接目标节点的账户，默认当前用户 |
| `CRI_ENDPOINT` | 条件必填 | 启用镜像检查/导入且节点使用 containerd 时填写真实 endpoint |

路径使用绝对路径，不含空白、引号、逗号或反斜线。`SHARED_ROOT` 末尾的斜杠会自动去掉。默认 `AGENT_RUNTIME_ROOT` 为
`$SHARED_ROOT/node-agent`，须位于 `/public`、`/mnt` 或 `/srv` 下；若共享目录位于其他位置，
需在高级配置中指定符合此条件、各节点共享可写且以 `/node-agent` 结尾的目录。
`NODE_FILE` 每行一个 Ready、可调度的 Kubernetes 节点。安装节点可为 1 个、2 个或更多，例如 100 个。当前安装入口将这些节点导入同一个 NodeFlavor，要求 CPU、内存和 HCU 容量一致。异构资源应按实际硬件配置多个 NodeFlavor。节点未安装设备插件时，可按现场情况使用 `--install-devices`。OpenSearch 默认副本数为 `min(3, 安装节点数)`，与平台管理节点数量分开计算。1 或 2 副本可安装，3 副本才具备三管理节点的故障容错能力。

开始前确认 kubeconfig API 地址可从 Pod 网络访问，安装账户能通过 SSH 访问每个选定节点，集群有可用的 StorageClass，节点的 CPU、内存和存储足以调度平台组件。节点镜像和归档路径须在目标节点可用。全离线且基础组件尚未安装时，提供本地 `CERT_MANAGER_CHART`、`INGRESS_CHART`、`SCHEDULER_CHART` 及各 Chart 引用的镜像。

以下配置块用于**逐步手动安装**：先进入包含 `SaFE`、`Web` 和 `3rdparty` 的源码根目录，
填写参数，再在同一个 Bash 会话中按顺序执行。手动流程包含镜像验收，因此这里显式填写镜像目录；
若要跳过镜像处理，使用脚本入口并将该参数留空。

```bash
set -euo pipefail
umask 077
export PYTHONDONTWRITEBYTECODE=1
# 填写实际值，或在执行本段前 export 同名变量。
export SHARED_ROOT=${SHARED_ROOT-}        # 例如 /public/primus-safe-runtime，目录须预先挂载
while [[ "$SHARED_ROOT" != / && "$SHARED_ROOT" == */ ]]; do
  SHARED_ROOT=${SHARED_ROOT%/}
done
export NODE_FILE=${NODE_FILE-}            # 节点清单的绝对路径
export STORAGE_CLASS=${STORAGE_CLASS-}    # 已有 StorageClass
export PUBLIC_IP=${PUBLIC_IP-}
export NOTIFICATION_WEB_BASE_URL=${NOTIFICATION_WEB_BASE_URL-}
export CLUSTER_ID=${CLUSTER_ID:-k8s}
export IMAGE_ARCHIVE_DIR=${IMAGE_ARCHIVE_DIR-}
export RELEASE_IMAGE_ARCHIVE_DIR=${RELEASE_IMAGE_ARCHIVE_DIR-}  # 使用 811 单包时留空
export SSH_USER=${SSH_USER:-${USER:-}}
export CRI_ENDPOINT=${CRI_ENDPOINT-}
: "${SHARED_ROOT:?请填写共享运行目录}"
: "${NODE_FILE:?请填写节点清单路径}"
: "${STORAGE_CLASS:?请填写已有 StorageClass}"
: "${IMAGE_ARCHIVE_DIR:?逐步安装需填写镜像目录；跳过镜像处理请使用脚本入口}"
```

### 高级配置与默认值

常规安装使用以下默认值。调整组件路径、镜像、SSH 或资源规格时再覆盖对应参数：

- `SRC`：脚本入口自动定位；下方手动配置块使用当前目录。各组件路径由 `SRC` 推导。
- `RESULTS_DIR`：默认 `$PRIMUSBENCH_SRC/result`，用于基准结果和训练日志；已有环境继续使用原目录。
- `SSH_PORT`、`SSH_IDENTITY_FILE`、`SSH_BATCH_MODE`、`NODE_SSH_HOSTS`：默认端口 22，使用本机 SSH 认证配置，允许交互密码；地址默认取 Node InternalIP。
- `TRAINING_OPERATOR_IMAGE_ARCHIVE`、`KUBERAY_IMAGE_ARCHIVE`：默认留空，使用通用归档或节点缓存。仅镜像包位于其他共享路径时填写；镜像目录非空且对应控制器缺失时才检查。
- `PRIMUSBENCH_IMAGE`：未设置时使用交付版本；显式设为 `""` 时读取源码 Chart 的 `primusbench.image`。
- `IMAGE_ARCHIVES`、`EXTRA_IMAGES`：Bash 数组，不能通过普通环境变量传给子脚本。脚本入口需修改脚本高级配置；手动流程直接修改下方数组。
- 其余镜像版本、Chart、控制器名称、超时、数据库名称和节点选择标签通常无需改动。镜像标签须与交付归档一致，不从文件名推断。

<details>
<summary>逐步手动安装：展开并执行默认参数初始化</summary>

这一段是后续手动命令所需的变量初始化。使用 `install.sh` 时无需执行本段。
标量使用 `export`，确保后续本地检查脚本能读取同一配置。

```bash
# ============================ 高级配置 =================================
# 通常无需修改；标量参数可用同名环境变量覆盖。
# 手动流程使用当前源码根目录，组件路径由 SRC 推导。源码须在各安装节点以相同路径可读。
export SRC=${SRC:-$(pwd -P)}
export ROBUST_SRC=${ROBUST_SRC:-$SRC/3rdparty/primus-robust}
export ANALYSIS_SRC=${ANALYSIS_SRC:-$SRC/3rdparty/training-analysis}
export NOTIFICATION_SRC=${NOTIFICATION_SRC:-$SRC/3rdparty/training-notification}
export PRIMUSBENCH_SRC=${PRIMUSBENCH_SRC:-$SRC/3rdparty/primusbench}

# 运行目录沿用现有布局；覆盖时需保证所有安装节点共享可见且安装账户可写。
export RESULTS_DIR=${RESULTS_DIR:-$PRIMUSBENCH_SRC/result}
export AGENT_RUNTIME_ROOT=${AGENT_RUNTIME_ROOT:-${SHARED_ROOT:+${SHARED_ROOT%/}/node-agent}}
export OPENSEARCH_AUDIT_ROOT=${OPENSEARCH_AUDIT_ROOT:-$SHARED_ROOT/write}
export SELECTOR=${SELECTOR:-primus-safe.install.cluster=$CLUSTER_ID}

# SSH：默认连接 Node InternalIP；地址不同才填写 NODE_SSH_HOSTS。
export SSH_PORT=${SSH_PORT:-22}
export SSH_IDENTITY_FILE=${SSH_IDENTITY_FILE:-}  # 安装机已有私钥路径；留空使用 SSH 默认认证。
export SSH_BATCH_MODE=${SSH_BATCH_MODE:-no}     # yes=仅免密认证；no=允许交互密码。
export NODE_SSH_HOSTS=${NODE_SSH_HOSTS:-}        # 例如 node-a=10.0.0.1 node-b=10.0.0.2。
export DOCKER_BIN=${DOCKER_BIN:-docker}
export CTR_BIN=${CTR_BIN:-ctr}
export CRICTL_BIN=${CRICTL_BIN:-crictl}

# 以下为 Bash 数组，需在脚本内填写，不能通过普通环境变量传入。
# IMAGE_ARCHIVES 留空时自动扫描 IMAGE_ARCHIVE_DIR；仅目录非空时生效。
# 示例：IMAGE_ARCHIVES=(/public/images/core.tar /public/images/operators.tar)
IMAGE_ARCHIVES=()
# 补充清单未列出、运行时动态使用的镜像，填写完整镜像名和版本。
# 示例：EXTRA_IMAGES=(registry.example.com/team/worker:v1)
EXTRA_IMAGES=()

# 训练控制器：健康实例复用；仅缺失时需要本地源码/Chart 和相应镜像。
export TRAINING_OPERATOR_SRC=${TRAINING_OPERATOR_SRC:-$SRC/3rdparty/training-operator}
export TRAINING_OPERATOR_OVERLAY=${TRAINING_OPERATOR_OVERLAY:-$TRAINING_OPERATOR_SRC/manifests/overlays/standalone}
export TRAINING_OPERATOR_IMAGE=${TRAINING_OPERATOR_IMAGE:-ghcr.io/kubeflow/training-v1/training-operator:v1-3f15cb8}
export TRAINING_OPERATOR_NAMESPACE=${TRAINING_OPERATOR_NAMESPACE:-kubeflow}
export TRAINING_OPERATOR_DEPLOYMENT=${TRAINING_OPERATOR_DEPLOYMENT:-training-operator}
export KUBERAY_CHART=${KUBERAY_CHART:-$SRC/SaFE/charts/kuberay-operator-1.4.2.tgz}
export KUBERAY_IMAGE=${KUBERAY_IMAGE:-primus-safe-kuberay-operator:v1.0.0}
export KUBERAY_NAMESPACE=${KUBERAY_NAMESPACE:-ray-system}
export KUBERAY_RELEASE=${KUBERAY_RELEASE:-kuberay-operator}
export KUBERAY_DEPLOYMENT=${KUBERAY_DEPLOYMENT:-kuberay-operator}
export KUBERAY_CPU=${KUBERAY_CPU:-1000m}
export KUBERAY_MEMORY=${KUBERAY_MEMORY:-4Gi}
export OPERATOR_WAIT_SECONDS=${OPERATOR_WAIT_SECONDS:-600}
# 归档默认来自通用镜像目录或节点缓存；仅镜像包放在其他共享路径时填写。
# 两项均仅在 IMAGE_ARCHIVE_DIR 非空且对应控制器缺失时生效。
export TRAINING_OPERATOR_IMAGE_ARCHIVE=${TRAINING_OPERATOR_IMAGE_ARCHIVE-}
export KUBERAY_IMAGE_ARCHIVE=${KUBERAY_IMAGE_ARCHIVE-}

# 交付镜像版本。覆盖时应与现场镜像包一致，不从归档文件名推断标签。
export APISERVER_IMAGE=${APISERVER_IMAGE:-primus-safe-apiserver:v1.0.1}
export RESOURCE_MANAGER_IMAGE=${RESOURCE_MANAGER_IMAGE:-primus-safe-resource-manager:v1.0.0}
export JOB_MANAGER_IMAGE=${JOB_MANAGER_IMAGE:-primus-safe-job-manager:pending-hang-merged-20261119-v1}
export WEBHOOKS_IMAGE=${WEBHOOKS_IMAGE:-primus-safe-webhooks:v1.0.1}
export WEB_IMAGE=${WEB_IMAGE:-primus-safe-web:shanghai-notice-20261120-v1}
export ADDON_RUNNER_IMAGE=${ADDON_RUNNER_IMAGE:-primus-safe-addon-runner:cas-retry-20261120-v2}
# AGENT、ANALYSIS、NOTIFICATION 镜像用于页面模板，本脚本不部署这三个组件。
export AGENT_IMAGE=${AGENT_IMAGE:-primus-safe-node-agent:v1.0.0}
export ANALYSIS_IMAGE=${ANALYSIS_IMAGE:-primus-safe-training-analysis:shanghai-time-20261119-v1}
export NOTIFICATION_IMAGE=${NOTIFICATION_IMAGE:-primus-safe-training-notification:shanghai-time-20261119-v1}
# 未设置时使用交付版本；显式传空值时读取源码 Chart 的 primusbench.image。
export PRIMUSBENCH_IMAGE=${PRIMUSBENCH_IMAGE-primus-safe-primusbench-runtime:v1.0.0}

# 日志与数据库默认值。OpenSearch auto=min(3,节点清单中的节点数)。
export OPENSEARCH_WAIT_SECONDS=${OPENSEARCH_WAIT_SECONDS:-900}
export ROBUST_DB_CLUSTER=${ROBUST_DB_CLUSTER:-robust-db}
export ROBUST_DB_NAME=${ROBUST_DB_NAME:-robust}
export ROBUST_DB_USER=${ROBUST_DB_USER:-robust}
export OPENSEARCH_REPLICAS=${OPENSEARCH_REPLICAS:-auto}
# 基础 Chart 可覆盖为本地目录/归档；使用仓库引用时需要相应网络访问。
export CERT_MANAGER_CHART=${CERT_MANAGER_CHART:-$SRC/SaFE/charts/cert-manager-v1.17.2.tgz}
export INGRESS_CHART=${INGRESS_CHART:-$SRC/SaFE/charts/ingress-nginx-4.12.0.tgz}
export SCHEDULER_CHART=${SCHEDULER_CHART:-$SRC/SaFE/charts/scheduler-plugins-0.31.8.tgz}
export INGRESS_IMAGE_REGISTRY=${INGRESS_IMAGE_REGISTRY:-registry.k8s.io}
export INGRESS_IMAGE_NAME=${INGRESS_IMAGE_NAME:-ingress-nginx/controller}
export INGRESS_IMAGE_TAG=${INGRESS_IMAGE_TAG:-v1.12.0}
export SCHEDULER_IMAGE=${SCHEDULER_IMAGE:-primus-safe-kube-scheduler:v1.0.0}
export SCHEDULER_CONTROLLER_IMAGE=${SCHEDULER_CONTROLLER_IMAGE:-registry.k8s.io/scheduler-plugins/controller:v0.31.8}
SKIP_DEVICES=true
RENDERER="$SRC/SaFE/bootstrap/install-manifests.py"
IMAGE_HELPER="$SRC/SaFE/bootstrap/install-images.py"
OPERATOR_HELPER="$SRC/SaFE/bootstrap/install-operators.py"
OPENSEARCH_HELPER="$SRC/SaFE/bootstrap/install-opensearch.py"
DATABASE_HELPER="$SRC/SaFE/bootstrap/install-database.py"
CONTEXT=${KUBE_CONTEXT:-$(kubectl config current-context)}
K=(kubectl --context "$CONTEXT")
H=(helm --kube-context "$CONTEXT")
CLUSTER_UID=$("${K[@]}" get namespace kube-system -o jsonpath='{.metadata.uid}')
SSH_ARGS=(-p "$SSH_PORT" -o "BatchMode=$SSH_BATCH_MODE")
[[ -z "$SSH_IDENTITY_FILE" ]] || SSH_ARGS+=(-i "$SSH_IDENTITY_FILE")
declare -A SSH_HOSTS NODE_RUNTIMES SELECTED_NODES
```

</details>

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
bash "$SRC/SaFE/bootstrap/install.sh" --check-primusbench-paths
test -x "$RENDERER"
test -d "$IMAGE_ARCHIVE_DIR"
test -w "$SHARED_ROOT"
for path in "$SRC" "$ROBUST_SRC" "$ANALYSIS_SRC" "$NOTIFICATION_SRC" \
  "$PRIMUSBENCH_SRC" "$SHARED_ROOT" "$IMAGE_ARCHIVE_DIR" "$RESULTS_DIR" "$AGENT_RUNTIME_ROOT"; do
  [[ "$path" == /* && "$path" != *[[:space:]]* && "$path" != *"'"* && "$path" != *','* && "$path" != *'\'* ]]
done
python3 - "$AGENT_RUNTIME_ROOT" <<'PY' || { printf 'Invalid AGENT_RUNTIME_ROOT: %s. Use a dedicated directory under /public, /mnt or /srv ending in /node-agent.\n' "$AGENT_RUNTIME_ROOT" >&2; exit 1; }
import os
import sys

path = sys.argv[1]
valid = os.path.normpath(path) == path and path.endswith('/node-agent') and path.startswith(('/public/', '/mnt/', '/srv/'))
sys.exit(0 if valid else 1)
PY
for path in "$RESULTS_DIR" "$AGENT_RUNTIME_ROOT/state" "$AGENT_RUNTIME_ROOT/journal"; do
  [[ ! -L "$path" ]]
  [[ ! -e "$path" || -d "$path" && -w "$path" ]]
done
node_names=$(python3 "$RENDERER" nodes-file "$NODE_FILE")
mapfile -t INSTALL_NODES <<< "$node_names"
((${#INSTALL_NODES[@]} > 0))
PUBLIC_IP=${PUBLIC_IP:-$("${K[@]}" get node "${INSTALL_NODES[0]}" -o json | jq -er '[.status.addresses[]|select(.type=="InternalIP")|.address][0]')}
[[ "$PUBLIC_IP" =~ ^[a-zA-Z0-9.-]+$ ]]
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
    --set-string "primusbench.image=$PRIMUSBENCH_IMAGE"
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
  IMAGE_DIRS=("$IMAGE_ARCHIVE_DIR")
  if [[ -n "$RELEASE_IMAGE_ARCHIVE_DIR" && "$RELEASE_IMAGE_ARCHIVE_DIR" != "$IMAGE_ARCHIVE_DIR" ]]; then
    test -d "$RELEASE_IMAGE_ARCHIVE_DIR"
    IMAGE_DIRS+=("$RELEASE_IMAGE_ARCHIVE_DIR")
  fi
  mapfile -d '' -t IMAGE_ARCHIVES < <(find "${IMAGE_DIRS[@]}" -maxdepth 1 -type f \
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
  "$AGENT_IMAGE" "$ANALYSIS_IMAGE" "$NOTIFICATION_IMAGE" "$PRIMUSBENCH_IMAGE" "$OPENSEARCH_IMAGE" "${EXTRA_IMAGES[@]}")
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
    "$SRC" "$ROBUST_SRC" "$ANALYSIS_SRC" "$NOTIFICATION_SRC" "$SHARED_ROOT" "${IMAGE_ARCHIVES[@]}"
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
  KUBE_CONTEXT="$CONTEXT" bash "$SRC/SaFE/bootstrap/install.sh" --check-legacy-devices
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
    ssh "${SSH_ARGS[@]}" "$SSH_USER@${SSH_HOSTS[$node]}" "test -w '$RESULTS_DIR'"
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
    # Validate the webhook before creating the OpenSearchCluster.
    admission_verified=false
    for attempt in {1..12}; do
      if probe=$(python3 "$RENDERER" opensearch-job-probe | "${K[@]}" create --dry-run=server -f - -o json) &&
         jq -e --arg key "${SELECTOR%%=*}" --arg value "${SELECTOR#*=}" '.spec.template.spec.nodeSelector[$key] == $value' <<< "$probe" >/dev/null; then
        admission_verified=true
        break
      fi
      sleep 5
    done
    [[ "$admission_verified" == true ]] || { echo 'OpenSearch security Job admission is not ready' >&2; exit 1; }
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

2026-11-19 起，分析、通知和内置安装器使用 `traceback-log-links-20261119-v1`。基础 811 镜像包需再配上本节末尾列出的三个增量归档；旧包不包含这次修复。

安装或升级 Node Agent 时，请使用同一发布版本的主 Chart、`addon-runner` 和 Node Agent Chart。安装器会核对线上 `primus-safe-fault` 中的策略摘要和内容，确保节点上报的故障能按控制面使用的规则处理。

出现 `live policy annotation mismatch` 时，比较 Runner 内置策略与线上 `primus-safe-fault`。主 Chart 的故障策略、Addon Runner 和 node-agent 镜像应使用本节列出的配套版本。

| 参数 | 当前镜像 | 离线归档 |
| --- | --- | --- |
| `ADDON_RUNNER_IMAGE` | `primus-safe-addon-runner:cas-retry-20261120-v2` | `primus-safe-addon-runner-cas-retry-20261120-v2.tar` |
| `AGENT_IMAGE` | `primus-safe-node-agent:v1.0.0` | `primus-safe-node-agent-v1.0.0.tar` |

将两个归档和同名 `.sha256` 文件放入 `IMAGE_ARCHIVE_DIR`，或提前将镜像加载到目标节点。在归档目录核对校验和。

```bash
sha256sum -c primus-safe-addon-runner-cas-retry-20261120-v2.tar.sha256
sha256sum -c primus-safe-node-agent-v1.0.0.tar.sha256
```

安装前可在已加载安装镜像的节点比较两个摘要，命令使用前文设置的 K 和 ADDON_RUNNER_IMAGE。

```bash
live_policy=$("${K[@]}" -n primus-safe get configmap primus-safe-fault \
  -o jsonpath='{.metadata.annotations.primus-safe\.hygon\.com/script-policy-digest}')
image_policy=$(docker run --rm --pull=never --read-only --network none --entrypoint jq \
  "$ADDON_RUNNER_IMAGE" -er '.scriptPolicyDigest' \
  /opt/primus-safe/addons/node-agent/config/fault-policy.yaml)
printf 'ConfigMap  %s\n镜像       %s\n' "$live_policy" "$image_policy"
test -n "$live_policy" && test "$live_policy" = "$image_policy"
```




打开第 15 节输出的页面地址，进入 `/addontemplate?type=helm`（使用本次 `PUBLIC_IP`），选择已导入集群，检查 Values 后按顺序部署：

| 顺序 | 模板 | Release | 命名空间 |
| --- | --- | --- | --- |
| 1 | node-agent.0.2.0 | node-agent | primus-safe |
| 2 | training-analysis.0.1.0 | training-analysis | primus-safe |
| 3 | training-notification.0.1.0 | training-notification | training-notification-system |

node-agent 依赖 resource-manager，使用 integrated 安装器生成锁和 canary 并验收；不要用缺少集群身份参数的裸 Helm install 替代。training-analysis 依赖 Robust/OpenSearch 的真实日志链路，分析组件正常后再部署通知。机器人地址由用户配置，不交付旧 token。当前通知版本持久化 Running 历史，首次进入通知“已开始运行”，真实再次进入才通知“已重新进入运行状态”。

通知组件的 Values 中，`webBaseURL` 应是用户浏览器能访问的平台地址。本环境为 `http://42.228.13.157:40937`。通知会按任务类型和任务 ID 生成具体详情链接：RayJob 使用 `/rayjob/detail?id=任务ID`，PyTorchJob 使用 `/training/detail?id=任务ID`。异常通知保留出错 Pod、Pod UID 和原始日志时间；进入详情页后，按这些信息查日志。

node-agent 启动后执行首轮 `run_nhc`，之后默认每 20 分钟执行。目标节点需预装 `/usr/local/bin/run_nhc`。页面部署时无需填写该程序的 SHA-256。

- `sys_run_nhc_211`：筛选后仍有故障时，添加 `NoSchedule` 污点。
- `gpu_topology_005`、`gpu_kfd_008`、`sys_pcie_bus_error_206`：继续检测和上报故障，取消加污点。

在 `node-agent.0.2.0` 的 Values 中修改原有 `node_agent` 下的分钟数，例如：

```yaml
node_agent:
  nhc_interval_minutes: 20
```

过滤规则在 `SaFE/node-agent/pkg/monitors/nhc_result.py` 的 `filter_findings()` 中维护。最近一次采集的原始输出保留在 `$AGENT_RUNTIME_ROOT/state/<节点名>/nhc/run_nhc.log`。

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

若改用脚本入口继续安装，确认已导出本手册的标量参数；自定义的 `IMAGE_ARCHIVES`、`EXTRA_IMAGES` 数组需另行填写到脚本高级配置区：

```bash
# 只读预检，不执行安装。
bash "$SRC/SaFE/bootstrap/install.sh" --dry-run
# 查看阶段后，自行选择失败阶段继续。
bash "$SRC/SaFE/bootstrap/install.sh" --list-steps
# 示例，确认后执行；脚本仍会先检查镜像、节点及训练控制器。
# bash "$SRC/SaFE/bootstrap/install.sh" --from robust
```

页面里的内置组件已有 Release 时只关联，不自动升级。修改 analysis/notification 业务代码后需构建新业务镜像并更新模板默认镜像；已安装组件按其现有配置执行明确的 Helm upgrade。Chart 模板变更还需更新 addon-runner 与 Resource Manager 中的内置 Chart 副本。

在安装所用源码的 `SaFE/bootstrap` 目录执行卸载，按提示选择 `y` 或 `n`。

```bash
cd "$SRC/SaFE/bootstrap"
bash uninstall.sh
```

卸载使用同目录 `install.sh` 的 `SHARED_ROOT` 查找运行文件和保存卸载记录。选择卸载 Training Operator 时，使用安装脚本配置的 `TRAINING_OPERATOR_OVERLAY`。需要先查看 SaFE 卸载范围时，可运行 `bash uninstall.sh --dry-run`。若安装时通过环境变量覆盖过路径，卸载时沿用这些值。

卸载的两个训练控制器选项相互独立，默认 n。选择 y 将删除对应 CR 实例（包含跨命名空间对象）、控制器、CRD、专用命名空间及相关资源；选择 n 则保留。共享资源、确认后新建的资源或阻塞 finalizer 会使卸载停止。源码、镜像和 Kubernetes 基础设施保留；PVC/PV 数据及运行文件是否删除由各自选项决定。

### Imported 集群故障 taint

Resource Manager 镜像为 `primus-safe-resource-manager:v1.0.0`。镜像包 `primus-safe-resource-manager-v1.0.0.tar` 与同名 `.sha256` 文件保存在 `/path/to/safe-images`。首次安装使用上文的 `RESOURCE_MANAGER_IMAGE`；已有部署更新时使用同一镜像引用。

当 `spec.importPolicy.allowClusterResourceMutation` 为 `true` 时，Resource Manager 将平台 Node 上的故障 `NoSchedule` taint 同步到 Kubernetes Node，并在故障恢复后清除自己写入的条目。故障是否需要 taint 由各监控项的 `action` 决定。系统和人工 taint 会保留。

验收时检查实际节点的 `spec.taints`。故障期间，未配置对应 toleration 的新 Pod 应收到 `FailedScheduling`，事件中应有对应的 `untolerated taint`。确认故障恢复后，检查该条目消失，并核对其他 taint。

故障页手动删除 node-agent 故障时，API Server 先清除该节点上对应检测 ID 的 Condition，再删除 Fault 和页面记录。Resource Manager 清除该 Fault 对应的平台 taint。node-agent 继续按原周期和阈值检查。再次报故障时会生成新记录，并按当时的策略决定是否加回 taint。点击删除时已经开始的检测，仍可能在完成后报出故障。

安装使用上文的 `APISERVER_IMAGE`。离线镜像归档 `primus-safe-apiserver-v1.0.0.tar` 及同名 `.sha256` 文件放在 `IMAGE_ARCHIVE_DIR`。已有部署更新 API Server 时，需要同步主 Chart 中用于清理对应 Condition 的 `nodes/status` patch 权限。

### Pending 任务的节点阻塞提示

Job Manager 镜像为 `primus-safe-job-manager:pending-hang-merged-20261119-v1`，同时包含 RayJob hang 处置和 Pending 节点、taint 提示。单镜像归档为 `primus-safe-job-manager-pending-hang-merged-20261119-v1.tar`，附带同名 `.sha256` 文件。首次安装使用上文的 `JOB_MANAGER_IMAGE`；已有部署更新前须核对 Helm 渲染差异，确保只更新 Job Manager。

当工作空间内符合任务约束的节点均不可调度时，任务详情的 Pending 提示会列出节点和阻塞原因，包含任务未容忍的 taint。有候选节点但资源不足时，提示仍显示缺少的资源。

### 基准测试入口

首次安装使用上文的 `WEB_IMAGE`。将离线包 `primus-safe-web-v1.0.0.tar` 和同名 `.sha256` 文件放入 `IMAGE_ARCHIVE_DIR`。安装脚本会从该目录按需导入镜像。

菜单中的基准测试入口为 `/preflight/ws`。旧地址 `/preflight` 会跳转到工作空间页面，旧详情链接也会跳转到对应的工作空间详情，并保留查询参数。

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
# 保留这里的旧资源名，确保升级时能定位旧组件并释放 exporter 的主机端口。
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

离线交付需包含真实镜像归档，并在全部目标调度节点核对镜像 ID。job-manager 归档通过第 1 节 `IMAGE_ARCHIVES` 或目录扫描导入；KubeRay 镜像也可放入通用归档目录，或通过 `KUBERAY_IMAGE_ARCHIVE` 指定其他共享路径。离线安装时，每个安装节点都需要加载这些镜像。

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

`ANALYSIS_IMAGE` 的发布默认值为 `primus-safe-training-analysis:traceback-log-links-20261119-v1`，并包含第 29 节的成功状态核对。原生恢复终态判定沿用此前修复：KubeRay 的 `jobDeploymentStatus=Complete/Failed/Suspended` 才开始收尾；单次应用 `FAILED` 出现在 `Running/Retrying/Initializing` 时继续发现 submitter 和分析日志。PyTorchJob 仍依据 `Succeeded/Failed=True` 条件收尾，日志识别规则保持原有行为。

旧版回退归档为 `$IMAGE_ARCHIVE_DIR/training-analysis-ray-native-terminal-20261030-v1.tar`；发布版归档为 `primus-safe-training-analysis-v1.0.0.tar`。在所有符合 analysis 节点选择器的目标节点加载并核对 Image ID 后再升级；共享盘有 tar 不代表节点运行时已加载。首次安装沿用本手册的镜像导入与页面模板流程。已经存在的 analysis Release 不会因默认值变化而自动升级，需要单独执行维护升级。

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

Node Agent 可直接使用镜像包中的版本标签。集成安装会在目标节点检查镜像是否可用，并核对 Pod 实际运行的镜像 ID 和构建信息。故障策略摘要继续用于检查策略版本。PrimusBench 只检查镜像字段是否已填写，镜像拉取由 Kubernetes 处理。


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


执行记录、发布前后值、渲染差异、归档镜像ID和校验日志：`/path/to/code/job_record/helm-release-20261103/`。


## 22. 硬件基准与用户模型任务

在基准页面选择“创建基准测试”运行 health、compute、network 或 storage。安装器通过 `PRIMUSBENCH_IMAGE` 选择硬件基准镜像。以下检查只读取本地硬件基准源码，可以在安装前单独执行。

```bash
bash "$SRC/SaFE/bootstrap/install.sh" --check-primusbench-paths
```

在“创建基准测试”中选择 model，填写工作空间挂载路径下的 .sh 文件和训练镜像。选择每组节点数（1、2、4 或 all）。留空手动分组框时按节点名自动分组，剩余不足一组的节点会跳过。手动分组时每行写一组，节点名用逗号分隔，提交前可以预览。提交后在基准测试详情查看各组状态和日志。

模型任务按每个 Pod 分配的 HCU 数量设置 NPROC_PER_NODE。Master 和 Worker 各自使用所在节点的分配数，自动和手动分组的脚本都可直接读取这个变量。脚本成功退出但没有内置评分时，报告为 UNRATED，任务仍正常完成。详情页的 Model 用户提交配置显示脚本路径和镜像。

基准结果目录由安装脚本的 RESULTS_DIR 设置。未填写时，安装器会创建 $PRIMUSBENCH_SRC/result。这个目录必须在所有目标节点用相同路径可读写。升级已有部署时，显式填写原来的 RESULTS_DIR 可继续读取之前的结果。任务容器启动后才会生成各组的训练日志。

本次升级保留已有结果目录 /path/to/primusbench-results。API Server、Resource Manager、Job Manager 和基准任务统一使用该路径。zz-p2jfv 已重新生成执行资源并完成执行，目录挂载和日志生成正常。网络、算力和存储通过，健康检查报告版本和设备异常，模型组因用户脚本未设置 NPROC_PER_NODE 而退出，最终任务为 Failed。模型日志位于结果目录的 k8s-zzz/f3aa1846-6f56-4cbb-93b9-fb42cc8d1f98 下面，按执行批次保存在 logs/rank-0/model/model-training.log。

09 节点的 Helm revision 5 已验证自动分组分配 1 张 HCU、手动分组分配 2 张 HCU，NPROC_PER_NODE 与容器内可见设备数相同，两项短测试均完成。zz-p2jfv 原脚本的 8 卡验证已启动 8 个训练进程并进入训练阶段，在 240 秒验证窗口内未完成首个迭代。已修正报告解析使用旧目录前缀的问题，并恢复 zz-p2jfv 的历史报告引用。前端 30 项测试和相关 Go 测试已通过。

模型测试使用用户提供的脚本和镜像，安装预检和模型运行无需生成或校验内置模型目录。升级时使用本版 API Server、Web、Resource Manager、Job Manager 和硬件基准镜像。

硬件基准运行镜像沿用 `primus-safe-primusbench-script-20261111-v1.tar` 中的版本。分组和结果路径更新使用本版 API Server、Web、Resource Manager 和 Job Manager 镜像。四个更新镜像在 `primus-safe-primusbench-groups-results-20261111-v1.tar` 中，附同名 `.sha256` 文件，安装时与原硬件基准镜像包一起放入 IMAGE_ARCHIVE_DIR。离线安装将镜像包放到 `IMAGE_ARCHIVE_DIR`，按第 4 节准备镜像。本次 Job Manager、Resource Manager 和 Web 更新镜像保存在 `primus-safe-primusbench-model-report-20261111-v2.tar`，附同名 SHA-256 文件。升级时导入该包。训练镜像需包含 Bash、Python 3 和脚本所需的框架及库，并使用明确的版本标签或镜像摘要。自行构建硬件基准镜像时，基础镜像需提供 SHCA 工具和与当前通信栈匹配的 `all_reduce_perf`。

### 2026-11-03 帮助页面 403 权限修复

Web 镜像使用 `primus-safe/safe-web:help-permissions-20261103-v1`。两份源手册文件修正为644，四个Web Dockerfile均在复制静态资源后规范目录755、文件644；不依赖构建机的umask，也不改为root worker或开放777。此次复用在线应用静态内容，仅修复权限，避免引入其他前端功能变化。

镜像增量包：`/path/to/image-staging/primus-safe-web-help-permissions-20261103.tar.gz`，同名`.sha256`校验文件及`.images.json`镜像清单。目标Web节点预加载该包。后续Helm升级保留 `--set-string web.image=primus-safe/safe-web:help-permissions-20261103-v1`；本次已通过正式Helm发布持久化该标签。

验收同时检查外层 `/help/user`、`/help/operations` 和实际内嵌 `/manuals/user/index.html`、`/manuals/operations/index.html`，避免仅外层SPA返回200而误认为正常。过程与验证记录在 `/path/to/code/job_record/help-403-20261103/`。未修改训练、Agent配置或帮助文档正文。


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

该次交付的 Web 镜像为 `primus-safe/safe-web:user-guide-build-20261103-v3`，当时已同步安装脚本与 Chart 默认值。镜像包为 `/path/to/image-staging/primus-safe-web-user-guide-build-20261103-v3.tar.gz`，附 `.sha256` 与同前缀 `.images.json`。当前安装脚本使用第 1 节的镜像，并通过 Helm 参数覆盖 Chart 中的历史默认值。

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

### 当时的镜像

下表为 2026-11-09 的历史镜像，当前安装以第 1 节和第 22 节为准。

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
| 两个证书文件 | `Web/apps/safe/public/setup-certs/enterprise-issuing-ca.crt`、`Web/apps/safe/public/setup-certs/enterprise-root-ca.crt` |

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

当前版的安装验证按第 22 节执行。分别选择硬件检测和 model，检查任务启动、状态和日志。

仓库外的历史整改记录包含逐文件变更和当时的测试结果。


### ANP 和证书打包

新版本的预处理镜像把 ANP 资料放在 /preprocess/apps/anp，容器内的 ANP 库使用 /opt/anp/build。升级 AINIC 任务时，使用同一版本的调度组件、入口脚本和预处理镜像。已有缓存可通过 ANP_SOURCE_CACHE 指定。

证书和安装脚本打包在 Web 的 setup-certs 目录。Authoring 从预处理镜像附带的文件安装证书。需要重新构建预处理镜像后，Authoring 才会使用新流程。

## 安装预检耗时与 SSH 排查

自动化预检使用已有免密配置，避免等待密码输入：

    SSH_BATCH_MODE=yes bash SaFE/bootstrap/install.sh --dry-run

看到 SSH/shared files check passed 后，脚本继续检查 Helm Release 和渲染安装清单。
这一步可能超过几十秒；不要仅凭上一条 SSH 提示认定连接超时。
如预检确实失败，先用同一用户和节点地址执行：

    ssh -o BatchMode=yes -o ConnectTimeout=10 <用户>@<节点地址> hostname

预检不安装组件。镜像构建还需要构建机能够访问基础镜像仓库及包仓库。


## 2026-11-19：Traceback 报警、具体任务链接和配套安装器

本次发布使用三个镜像，版本号均为 `traceback-log-links-20261119-v1`：

| 镜像 | 用途 |
| --- | --- |
| `primus-safe-training-analysis:traceback-log-links-20261119-v1` | 识别带日志前后缀的 Traceback；发现明确开头就记录事件，不等堆栈收齐 |
| `primus-safe-training-notification:traceback-log-links-20261119-v1` | 简短报警、出错 Pod、Pod UID、原始日志时间，以及该任务自己的详情页链接 |
| `primus-safe-addon-runner:traceback-log-links-20261119-v1` | 携带配套的分析和通知 Chart，供页面首次安装使用；沿用原 Node Agent 安装内容 |

交付目录：`/public/home/zhaoyu/zhougf/final-images`。移交其他环境时，把下面三个归档及校验文件复制到所有安装节点均可读取的镜像目录：

```text
primus-safe-training-analysis-traceback-log-links-20261119-v1.tar
primus-safe-training-notification-traceback-log-links-20261119-v1.tar
primus-safe-addon-runner-traceback-log-links-20261119-v1.tar
```

每个归档都有同名 `.sha256` 校验文件；镜像 ID、归档大小和校验和记录在 `training-log-links-20261119-v1.images.json`。导入前用 `sha256sum -c 文件名.tar.sha256` 检查，然后按实际节点运行时执行 `docker load -i 文件名.tar` 或使用安装脚本的镜像导入功能。

首次安装时，`install.sh` 已使用上面的默认镜像。设置 `NOTIFICATION_WEB_BASE_URL` 为用户浏览器打开平台的地址；本环境为：

```bash
export NOTIFICATION_WEB_BASE_URL=http://42.228.13.157:40937
```

这个变量会写入页面模板的 `trainingNotification.webBaseURL`，通知 Chart 再将它传给 `PRIMUS_SAFE_WEB_BASE_URL`。留空时，脚本采用 `http://$PUBLIC_IP:32494`；有外部端口映射时要显式填写外部地址。RayJob 链接为 `/rayjob/detail?id=任务ID`，PyTorchJob 链接为 `/training/detail?id=任务ID`。链接进入具体任务详情页，日志仍需按通知里的 Pod 和时间查看。

已有 Release 不会因重新点击页面安装而升级。先备份 `helm get values`、Deployment 和 `helm history`，将新镜像导入所有可能调度到的节点，再执行：

```bash
helm upgrade training-analysis "$ANALYSIS_SRC/charts/training-analysis" \
  -n primus-safe --reuse-values \
  --set-string image.repository=primus-safe-training-analysis \
  --set-string image.tag=traceback-log-links-20261119-v1 \
  --wait --atomic --timeout 10m

helm upgrade training-notification "$NOTIFICATION_SRC/charts/training-notification" \
  -n training-notification-system --reuse-values \
  --set-string image.repository=primus-safe-training-notification \
  --set-string image.tag=traceback-log-links-20261119-v1 \
  --set-string webBaseURL="$NOTIFICATION_WEB_BASE_URL" \
  --wait --atomic --timeout 10m
```

同时更新主 Release 的 `resource_manager.addon_runner_image` 和模板 Release 的 `trainingAnalysis.image`、`trainingNotification.image`、`trainingNotification.webBaseURL`，保留其他现有值。升级主 Chart 前先对比渲染结果，避免覆盖现场其他配置。模板更新后，按第 15 节刷新 `helmStatus.values` / `valuesYaml` 缓存。仅修改本地默认值不会改变线上已有模板。

更新后检查两个 Deployment Ready、新 Pod 的镜像 ID、通知容器中的 `PRIMUS_SAFE_WEB_BASE_URL`，以及页面模板中的镜像和网站地址。用离线日志回放或本地模拟 Webhook 验证格式，不需要向真实群聊发送测试消息。回退时使用更新前记录的 Helm revision；旧镜像及归档应保留。


## v1.1.0 离线镜像包（2026-11-19）

镜像压缩包位于 /public/home/zhaoyu/zhougf/final-images/primus-safe-811-v1.1.0/primus-safe-811-v1.1.0.tar.gz。它与同目录的 .tar 包含同一组镜像。installation/INSTALLATION-CONFIGS-v1.1.0.tgz 提供配套源码配置增量。

在各目标节点导入镜像，然后按新集群设置节点清单、共享运行目录、StorageClass 和入口地址，再执行安装脚本。

```bash
cd /public/home/zhaoyu/zhougf/final-images/primus-safe-811-v1.1.0
sha256sum -c primus-safe-811-v1.1.0.tar.gz.sha256
docker load -i primus-safe-811-v1.1.0.tar.gz
bash /public/home/zhaoyu/zhougf/code/open/cluster-manager-das/primus-safe/SaFE/bootstrap/install.sh
```

安装脚本准备 node-agent、training-analysis、training-notification 的页面模板。用户进入模板页面检查 Values，点击部署这三个组件。三个基础 Chart 随源码提供，供离线安装使用。


## 2026-11-19 上海时间显示版本

当前发布镜像：`primus-safe-web:shanghai-notice-20261120-v1`、`primus-safe-training-analysis:shanghai-time-20261119-v1`、`primus-safe-training-notification:shanghai-time-20261119-v1`、`primus-safe-addon-runner:cas-retry-20261120-v2`。

页面时间、日期选择框、Grafana 展示时区、飞书通知、故障说明和复制的诊断报告统一使用 `Asia/Shanghai`（UTC+8）。例如 `2026-11-19T02:06:47Z` 显示为 `2026-11-19 10:06:47`；报告中保留 `+08:00` 时区标识。原始日志、API 时间字段、事件比较、超时计算和去重仍使用原有数据。日期选择框只转换显示，回传 API 的实际时刻不变。

本版本从当前完整源码编译 Web、training-analysis 和 training-notification；analysis 镜像包含全部 parser 源码。原有 Traceback、日志入口、具体任务链接、verl 指标、RayJob 卡住检测、成功状态核对和首页统计功能保留。并发数、Leader 选举、调度与恢复策略未调整。

已有安装需显式升级对应 Helm Release，沿用现有 values，仅更新这些镜像。只更新安装默认值不会自动升级已安装组件。镜像加载到所有可调度节点后再升级；主 Release 同时保存 `web.image` 和 `resource_manager.addon_runner_image`，其他组件配置与镜像保持现场值。


## 2026-11-20 通知卡片时间显示修复

Web 镜像更新为 `primus-safe-web:shanghai-notice-20261120-v1`。RayJob 和 PyTorchJob 详情页共用的通知卡片，“最近发送”改为上海时间并标注 UTC+8。例如原始 `2026-11-20T01:27:38.932577687Z` 显示为 `2026-11-20 09:27:38（UTC+8）`。通知记录、发送逻辑和原始时间字段保持原样。本次只升级 Web，使用当前完整前端源码构建，其他组件沿用现场版本。

### Node Agent 页面安装并发更新修复（2026-11-20）

Addon Runner primus-safe-addon-runner:cas-retry-20261120-v2 修复安装前 Resource Manager 校验遇到节点状态更新时直接失败的问题。临时 Condition 和策略的写入、清理最多尝试 8 次，每次重新读取对象，仅在确认版本变化后重试；保留 UID、已有记录和策略值校验。权限错误或对象替换仍停止安装。

本次仅更新安装器，Node Agent 运行镜像及 NHC 过滤规则不变。页面安装使用 Resource Manager 的 PRIMUS_ADDON_RUNNER_IMAGE；导入镜像后还需更新该引用。已失败的安装 Job 不会自动重跑，需要重新发起安装尝试。

页面安装保留 Pod 就绪、运行镜像一致性、Resource Manager 消费链路以及全部启用检测项的首轮新结果校验。首轮通过后即结束安装，不再固定等待第二轮独立结果；Node Agent 继续按配置周期检测，NHC 默认每 20 分钟一次。
