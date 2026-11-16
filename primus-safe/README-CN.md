# Primus-SaFE

[English](README.md) | 简体中文

Primus-SaFE 是面向海光 HCU 集群的 Kubernetes 训练容错与观测平台。本仓库基于 [Advanced Micro Devices 上游 Primus-SaFE](third_party/provenance.json) 适配，当前使用说明聚焦 **PyTorchJob 分布式训练**和 **RayJob 承载的 Slime 和 verl 训练**：提交任务、配置失败重试、定位训练异常，并在同一控制台查看日志、资源曲线和节点状态。

任务通过 SaFE `Workload` 统一管理，再生成 Kubeflow `PyTorchJob` 或 KubeRay `RayJob`。训练重启后能否从已有进度继续，取决于训练脚本是否保存并加载 checkpoint；平台不会替训练框架自动实现断点续训。

## 许可证与 HYGON 修改归属

本仓库基于 [Advanced Micro Devices / Primus-SaFE](third_party/provenance.json)
的 `main` 分支开发，固定上游基线为 `96275cea7ad9eddc91b852400c34275101f2d34c`。
Modified by Hygon Information Technology Co., Ltd., 2026.
海光贡献包括 HCU 资源与调度适配、训练恢复、日志分析与通知集成、节点筛选与监测、
安装流程及控制台改进；该归属仅覆盖相应修改，不声称拥有未修改的上游或第三方材料。
除组件另有许可声明外，代码及数据采用 `Apache-2.0`，完整正文见
[APACHE-2.0.txt](APACHE-2.0.txt)。原始 [LICENSE](LICENSE) 保持不变，
其中上游文字、图片的 `CC-BY-4.0` 范围及原有署名、许可声明继续保留。
第三方组件的来源、当前版本及尚待确认的来源或再分发事项见
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)，不由本仓库统一重新许可。

## 功能与查看入口

| 能力 | 如何使用 | 在哪里查看 |
| --- | --- | --- |
| PyTorch 训练容错 | 创建 PyTorch 任务，开启自动重启并设置重启次数；训练脚本配置 checkpoint 保存与恢复 | **训练 → PyTorch**（`/training`）→ 任务详情的状态、时间线、Pod 和日志 |
| RayJob 训练容错 | 以 RayJob 提交 Slime 或 verl 启动命令，配置统一重启预算和持久化训练输出 | **训练 → RayJob**（`/rayjob`）→ 任务详情的状态、时间线、Pod 和日志 |
| cluster_manager 日志监控、解析与飞书通知集成 | 接入既有日志链路，部署 `training-analysis`、`training-notification`，为任务开启通知 | 任务详情的**日志**、PyTorch 日志旁的故障时间线、**训练通知**卡片，以及飞书机器人消息 |
| 训练前节点筛选（基准测试） | 在 **Bench / 基准测试**选择候选节点和检测套件，按结果选择训练节点或排除异常节点 | `/preflight/ws` |
| PyTorch TensorBoard | 开启 TensorBoard，填写训练实际写入的事件文件目录 | PyTorch 任务详情 → **TensorBoard** |
| HCU、CPU 等资源曲线 | 运行任务后选择训练节点和时间范围 | PyTorch / RayJob 任务详情 → **资源监控** |
| 集群节点后台实时监测 | 为目标集群部署 integrated 模式的 `node-agent`，持续检查节点健康 | **Nodes / 节点**（`/nodes`）、节点详情、**Faults / 故障**（`/fault`） |

菜单名称随页面语言变化；上表路径可用于定位入口。管理菜单需要对应权限。

## 下载源码

克隆发布仓库后，按 [INSTALL_SOURCE.md](INSTALL_SOURCE.md) 安装。PrimusBench 提供健康、算力、网络和存储检查。在“创建基准测试”的原表单选择 model，填写训练脚本路径和镜像。

## 未安装 HCU 组件的集群

`3rdparty/hcu/` 提供可直接用 `kubectl apply -f` 安装的 Kubernetes 清单。已有 HCU 组件的集群复用现有组件；尚未安装时，可按下面的顺序安装。

节点需先装好 HCU 驱动及清单挂载的 HyHAL 依赖，组件镜像需能够拉取或已离线导入。安装账号需有 `kube-system` 中相关资源及集群级 RBAC 的创建权限，集群需允许清单中的特权容器和主机目录挂载。这些 YAML 安装的是 Kubernetes 组件，不会安装节点驱动。

| 清单 | 用途 | 来源项目 |
| --- | --- | --- |
| [`k8s-hcu-label-node.yaml`](3rdparty/hcu/k8s-hcu-label-node.yaml) | 识别 HCU 节点并添加标签，供设备插件和监控组件选择节点 | [HYGON-AI/k8s-hcu-label-node](https://github.com/HYGON-AI/k8s-hcu-label-node) |
| [`k8s-hcu-plugin.yaml`](3rdparty/hcu/k8s-hcu-plugin.yaml) | 向 kubelet 注册 HCU 资源，供训练 Pod 申请设备 | [HYGON-AI/k8s-hcu-device-plugin](https://github.com/HYGON-AI/k8s-hcu-device-plugin) |
| [`hcu-exporter.yaml`](3rdparty/hcu/hcu-exporter.yaml) | 导出 HCU 指标，供 Prometheus 或 VictoriaMetrics 等采集 | [HYGON-AI/hcu-exporter](https://github.com/HYGON-AI/hcu-exporter) |

在 primus-safe 仓库根目录执行。先检查清单中的镜像、节点选择条件和主机挂载路径是否适合现场，再安装缺少的组件：

```bash
kubectl apply -f 3rdparty/hcu/k8s-hcu-label-node.yaml
kubectl apply -f 3rdparty/hcu/k8s-hcu-plugin.yaml
kubectl apply -f 3rdparty/hcu/hcu-exporter.yaml

kubectl -n kube-system get daemonset hcu-label-node hcu-device-plugin hcu-exporter
kubectl get nodes -L hygon.com/hcu
```

设备插件和 exporter 依赖节点上的 `hygon.com/hcu=true` 标签；若 DaemonSet 没有调度到目标节点，先检查标签组件及节点标签。exporter 的指标端口为 `16080`，安装后仍需接入现有监控采集配置，才会在监控平台形成曲线。

目录中另有 [`hcu-dra-driver.yaml`](3rdparty/hcu/hcu-dra-driver.yaml)，仅用于采用 DRA 设备分配的集群。使用前确认集群支持清单中的 `resource.k8s.io/v1` API，并准备好 DRA 所需运行环境及目标节点的 `hcu=on` 标签；按需单独执行：

```bash
kubectl apply -f 3rdparty/hcu/hcu-dra-driver.yaml
```

DRA 不属于上面三个常规组件的默认安装步骤；不要直接对整个 `3rdparty/hcu/` 目录批量 apply。组件版本、镜像和参数以本仓库随附清单为准，更多配置见表中的来源项目。

## 安装与首次使用

本版提供 Linux x86-64 离线镜像包 `primus-safe-811-v1.0.0.tar`，包含平台、训练控制器和相关组件镜像。训练任务使用的镜像、模型和数据由用户准备。

**下载并导入镜像包**

填写下载目录地址后，在每个目标 Docker 节点上执行。网站支持断点续传时，下载中断后重新执行同一条命令即可。

```bash
base_url='http://42.228.13.241:18000/others'  # 填写镜像包所在目录的下载地址
wget -c "$base_url/primus-safe-811-v1.0.0.tar" &&
wget -O primus-safe-811-v1.0.0.tar.sha256 "$base_url/primus-safe-811-v1.0.0.tar.sha256" &&
sha256sum -c primus-safe-811-v1.0.0.tar.sha256 &&
docker load -i primus-safe-811-v1.0.0.tar
```

安装时把 `IMAGE_ARCHIVE_DIR` 和 `RELEASE_IMAGE_ARCHIVE_DIR` 都显式留空。也可以把镜像包放在各节点都能读到的共享目录，用 `IMAGE_ARCHIVE_DIR` 指定这个目录，`RELEASE_IMAGE_ARCHIVE_DIR` 留空，由脚本检查并导入。

两种方式的命令和现场参数见 [安装手册](INSTALL_SOURCE.md)。需要自行构建组件时，参见[镜像构建手册](docs/image-build/README.md)。

1. **准备环境**：已有 Kubernetes、海光设备驱动和共享存储；准备 kubectl、Helm、源码与离线镜像，按手册第 1–2 节填写现场路径、节点、入口地址和 StorageClass。
2. **准备训练运行环境**：按上述任一方式导入镜像。手册第 3–8 节说明 Training Operator、KubeRay 和 HCU 设备检查。
3. **部署平台与日志基础设施**：按第 9–15 节部署 SaFE、导入集群和节点、配置基准测试 SSH、部署 Robust 日志链路并完成验收。
4. **安装观测组件**：按第 16 节，在 **Catalog / 组件模板**（`/addontemplate?type=helm`）依次部署 `node-agent`、`training-analysis`、`training-notification`，在 **Addons / 组件**（`/addons`）确认状态。
5. **创建工作空间并验收训练**：为工作空间配置节点、共享存储及 `Train` / `Ray` 能力，将训练用户加入空间；分别提交小规模 PyTorch 和 RayJob，核对日志、重试、资源曲线及通知。

首次安装默认不会自动部署上述三个观测组件。已有环境升级按安装手册第 19–21 节执行；重跑首次安装不等于升级，RayJob 容错需要使用手册指定的配套 KubeRay 版本。

**权限提示**：新注册用户默认是普通用户，即使用户名是 `admin` 也不会自动成为系统管理员。需要由管理员分配工作空间；系统管理里的 **Workloads** 菜单与工作空间内的训练入口权限不同。

## 训练示例入口

[`docs/examples/`](docs/examples/) 提供页面创建任务时填写的 Entrypoint，以及在后端／管理节点终端执行 `kubectl apply` 的 YAML：

| 任务类型 | 页面 Entrypoint 参考 | `kubectl apply` 使用的 YAML |
| --- | --- | --- |
| Megatron / PyTorchJob | [`pytorchjob-entrypoint`](docs/examples/pytorchjob/pytorchjob-entrypoint) | [`pytorchjob-safe.yaml`](docs/examples/pytorchjob/pytorchjob-safe.yaml) |
| Slime / RayJob | [`rayjob-entrypoint`](docs/examples/rayjob/slime/rayjob-entrypoint) | [`rayjob-safe.yaml`](docs/examples/rayjob/slime/rayjob-safe.yaml) |
| verl / RayJob | [`rayjob-entrypoint`](docs/examples/rayjob/verl/rayjob-entrypoint) | [`rayjob-safe.yaml`](docs/examples/rayjob/verl/rayjob-safe.yaml) |

RayJob 目录还提供页面示例引用的 Slime 启动脚本 [`run_safe_rayjob_qwen3_4b.sh`](docs/examples/rayjob/slime/run_safe_rayjob_qwen3_4b.sh)。使用前应将该脚本及其框架依赖放到训练容器内实际可见的对应路径。

**示例 YAML 均设置 `spec.maxRetry: 0`，即关闭自动重启；需要重试时请自行修改**，例如改为 `3`。页面创建任务时，重启次数在高级选项中单独设置，粘贴 Entrypoint 不会设置该次数。

## 创建 PyTorch 训练任务

SaFE 持续跟踪训练任务状态；满足恢复条件的失败或命中已配置恢复规则的节点故障，可触发训练作业重建与重新调度。失败恢复受 `maxRetry` 限制，应用通过 checkpoint 继续训练。并非每条错误日志都会触发重启，节点故障的恢复行为也取决于启用的监测与处置规则。

### 从页面创建

1. 登录控制台，选择已授权且启用 `Train` 的工作空间，进入 **训练 → PyTorch**（`/training`），点击创建。
2. 填写任务名、训练镜像和启动脚本；设置节点数或指定节点，以及每节点 CPU、HCU、内存、共享内存等资源。确认训练代码、数据集和 checkpoint 目录已通过工作空间存储挂载到容器。
3. 启动脚本使用平台注入的 `NNODES`、`NODE_RANK`、`MASTER_ADDR`、`MASTER_PORT`、`GPUS_PER_NODE` 组织分布式训练；不要把节点数量、rank 或主节点地址固定成其他任务的值。
4. 在高级选项中开启**自动重启**并设置次数，例如 `3`；按需启用 TensorBoard、填写事件目录，并配置飞书通知。
5. 提交后打开任务详情：在 **Pod** 查看落点和单 Pod 日志，在**时间线**查看生命周期，在**日志**查看训练输出与可用的故障诊断，在**资源监控**查看曲线。

页面 Entrypoint 示例：**[pytorchjob-entrypoint](docs/examples/pytorchjob/pytorchjob-entrypoint)**。将文件内容整段复制到任务的 **Entrypoint／启动脚本**输入框，包括末尾的 `PRIMUS_SAFE_TRAINING_WRAPPER` 标记；同时配置 Master 和 Worker 时，两种角色均使用该包装脚本。按容器内实际路径修改第一行的训练脚本和日志根目录，并选择具备所需训练框架及 DTK 环境的镜像。页面入口与 YAML 示例引用的现场训练脚本不同，请按选用的示例调整。

### 从终端创建

在已配置目标集群 `kubectl` 的后端／管理节点上，使用下面的完整 YAML 创建任务。

完整示例：**[pytorchjob-safe.yaml](docs/examples/pytorchjob/pytorchjob-safe.yaml)**。它保留了现场分布式启动包装脚本和按 `dispatch-N` 保存日志的方式。

示例中的 PrimusBench 训练脚本还要求在任务环境变量中填写 `DATASET_PATH`、`TOKENIZER_PATH`、`CHECKPOINT_PATH`，路径必须在训练容器内可见。包装脚本会用 SaFE 注入的 `GPUS_PER_NODE` 设置 `PRIMUSBENCH_ASSIGNED_HCU_COUNT`，满足脚本的设备分配检查；无需手填固定卡数。

在仓库根目录执行以下准备命令，**编辑完成后再提交**：

```bash
cp docs/examples/pytorchjob/pytorchjob-safe.yaml /tmp/my-pytorch-safe.yaml
${EDITOR:-vi} /tmp/my-pytorch-safe.yaml
```

至少修改：唯一的 `metadata.name`、显示名、用户 ID/用户名、`spec.workspace`、镜像、资源数量、训练脚本及日志路径。示例使用现场账号 `root`、空间 `k8s-aa`、每节点 8 卡以及现场共享目录，不能直接当作通用默认值。

**原始示例为 `maxRetry: 0`，即关闭自动重启。** 验证容错前，在自己的副本中改为正整数，例如：

```yaml
spec:
  maxRetry: 3
```

这只是需修改的字段片段，不能单独作为任务清单提交。确认配置后执行：

```bash
kubectl apply --dry-run=server -f /tmp/my-pytorch-safe.yaml
kubectl apply -f /tmp/my-pytorch-safe.yaml
```

该文件创建的是集群级 `hygon.com/v1 Workload`，平台生成的 PyTorchJob 位于 `spec.workspace` 对应的命名空间。直接提交原生 PyTorchJob 不等同于通过 SaFE 创建训练任务。

## 创建 Slime / RayJob 训练任务

### 从页面创建

1. 选择已授权且启用 `Ray` 的工作空间，进入 **训练 → RayJob**（`/rayjob`），点击创建。
2. 配置 Header、按需配置 Worker 的镜像、资源和副本数。使用包含 Slime 及其依赖的镜像，并确认模型、数据和输出目录已挂载。
3. 配置容器环境初始化命令，以及 **Ray Job Entrypoint** 中真正执行训练的 Slime 启动命令。前者准备环境，后者是提交给 Ray 的应用入口。
4. 在高级选项中开启自动重启并设置次数；在 Slime 启动脚本中配置 checkpoint 的持久化与恢复，按需开启通知。
5. 提交后在任务详情查看 Header / Worker / Submitter Pod、训练日志、时间线及资源监控。业务报错优先结合 Submitter 和相关训练 Pod 日志定位。

页面字段参考：**[rayjob-entrypoint](docs/examples/rayjob/slime/rayjob-entrypoint)**。该文件是带标签的填写说明，不是一段可以整体执行的脚本，应分别填写：

- **“顶部”命令** → **Ray Job Entrypoint**：填写其中的 `bash .../run_safe_rayjob_qwen3_4b.sh` 命令。页面中填写普通命令文本，无需自行转为 Base64。
- **`header / worker:` 部分** → **Header / worker 的 Entrypoint／启动脚本**：填写环境初始化内容。
- **“镜像”** → Header 镜像输入框：示例为 `<Image>:<Image tag>`。

使用前查看配套的 [Slime 启动脚本](docs/examples/rayjob/slime/run_safe_rayjob_qwen3_4b.sh)，按任务修改工作目录、模型、数据、输出路径和设备分配。脚本还依赖实际 Slime 环境中的 `common_env.sh` 和 `run_qwen3_4b.sh`；在页面中填写脚本路径不会将这些文件上传到容器。

### 从终端创建

在已配置目标集群 `kubectl` 的后端／管理节点上，使用下面的完整 YAML 创建任务。

完整示例：**[rayjob-safe.yaml](docs/examples/rayjob/slime/rayjob-safe.yaml)**，对应现场 Slime / Qwen3-4B 训练入口。

```bash
cp docs/examples/rayjob/slime/rayjob-safe.yaml /tmp/my-ray-safe.yaml
${EDITOR:-vi} /tmp/my-ray-safe.yaml
```

除用户、空间、资源和镜像外，需同时检查两处入口：

- `spec.entryPoints`：Header 环境初始化脚本。示例加载 `spec.env.RAY_FRAMEWORK_ENV_FILE` 指定的文件，并检查模型文件。
- `spec.env.RAY_FRAMEWORK_ENV_FILE`：将 `/absolute/path/to/framework/common_env.sh` 替换为容器内实际可见的框架环境脚本。
- `spec.env.RAY_TRAINING_SCRIPT`：将 `/absolute/path/to/framework/train.sh` 替换为实际 Slime 启动脚本路径；可调整配套的 [`run_safe_rayjob_qwen3_4b.sh`](docs/examples/rayjob/slime/run_safe_rayjob_qwen3_4b.sh) 后放入已挂载的共享目录。
- `spec.env.RAY_JOB_ENTRYPOINT`：实际 Ray 应用命令的 **Base64 字符串**。示例中的编码命令会读取 `RAY_TRAINING_SCRIPT` 环境变量，仅修改该脚本路径无需重新编码；修改命令本身时才需重新编码。

使用自定义命令时，例如生成其编码值后填入 YAML：

```bash
printf '%s' 'bash /shared/project/slime/run_training.sh' | base64 | tr -d '\n'
printf '\n'
```

`/shared/project/slime/run_training.sh` 是占位路径，需要替换为容器实际可见的脚本。示例同样默认 `maxRetry: 0`；需要自动重启时，在副本中改为例如 `maxRetry: 3`。完成编辑后：

```bash
kubectl apply --dry-run=server -f /tmp/my-ray-safe.yaml
kubectl apply -f /tmp/my-ray-safe.yaml
```

平台会从该 Workload 生成 RayJob。当前 RayJob 使用**统一应用重启预算**：`maxRetry=N` 表示首次启动之后最多重启 N 次，KubeRay 原生恢复与 SaFE 卡住兜底共用额度；`0` 也关闭 KubeRay 原生重试。原生进入失败终态后，不再启动另一轮外层重试。具体版本要求与恢复规则见安装手册第 20 节。

## 创建 verl / RayJob 训练任务

在 **训练 → RayJob** 创建任务，按 [页面填写示例](docs/examples/rayjob/verl/rayjob-entrypoint) 设置顶部的 **Ray Job Entrypoint** 和 Header 初始化命令。有 Worker 时也填写初始化命令。启动脚本使用 `--rayjob` 连接 KubeRay 创建的集群。

也可以提交 [verl YAML](docs/examples/rayjob/verl/rayjob-safe.yaml)。示例使用单节点 8 张 HCU。提交前检查工作空间、账号和镜像，并确认容器能访问 verl 脚本、模型与数据。

```bash
kubectl apply -f docs/examples/rayjob/verl/rayjob-safe.yaml
```

## 查看训练状态与容错过程

页面中的 PyTorch / RayJob 列表可按任务名查找由页面或上述 YAML 创建的任务。详情中的状态、时间线、Pod 和日志用于判断“等待调度、运行、重启还是最终失败”。PyTorch 故障时间线可展示已关联的训练日志和节点侧证据；RayJob 的原生恢复不一定增加 SaFE dispatch 次数，需同时查看 RayJob 状态。

终端也可以查看，先替换下面的任务名和空间：

```bash
WORKLOAD=my-training-name
WORKSPACE=k8s-aa
POD=my-training-pod
CONTAINER=my-training-container

kubectl get workloads.hygon.com "$WORKLOAD" -o yaml
kubectl get pytorchjobs.kubeflow.org -n "$WORKSPACE"
kubectl get rayjobs.ray.io -n "$WORKSPACE"
kubectl get pods -n "$WORKSPACE" -o wide
kubectl get events -n "$WORKSPACE" --sort-by=.metadata.creationTimestamp

# 从上面的列表选择当前任务的 Pod 和容器，再查看输出。
kubectl logs -n "$WORKSPACE" "$POD" -c "$CONTAINER" --tail=200 -f
```

容错使用要点：训练进程应将真实错误返回为非零退出码；checkpoint 写到共享持久化目录，并在重启时加载。容器本地临时文件不能替代持久化 checkpoint。超过重试预算、入口脚本错误或资源不足都需要查看详情后处理，重启本身不保证训练恢复到原步数。

## 日志解析与飞书通知

平台接入 cluster_manager 既有的日志监控、解析及飞书通知能力，当前交付通过以下链路呈现：

`训练 Pod 标准输出 → Fluent Bit / OpenSearch → Robust Analyzer → training-analysis → training-notification → 飞书`

1. 管理员按安装手册完成日志链路和分析、通知组件部署，确认日志功能已启用。分析覆盖 PyTorch 的 Master / Worker，以及 RayJob 的 Header / Worker / Submitter。
2. 训练日志输出到 stdout/stderr；仅写入容器内部文件的内容不会因此自动进入日志采集链路。解析结果取决于当前规则和日志格式，Megatron、Slime 等训练指标应保留可识别的输出格式。
3. 在创建任务时开启**训练通知**，填写自己的飞书自定义机器人 Webhook，设置进度通知间隔并发送测试消息。现有任务可在详情的通知卡片中按权限配置；不要把真实 Webhook 提交到仓库。
4. 在详情的**日志**查看输出，在 PyTorch 日志旁查看已识别故障及日志定位；在**训练通知**卡片查看订阅和投递状态，在飞书查看进度、可识别的 checkpoint、故障、重启和终态消息。

通知或解析组件异常不会替代任务本身的状态判断。需要后台排查时，管理员可查看：

```bash
kubectl get traininganalysissessions.analysis.primus-safe.io -A
kubectl get traininganalysisevents.analysis.primus-safe.io -A
kubectl get trainingnotificationsubscriptions.notifications.primus-safe.io
```

## 训练前节点筛选：基准测试

1. 进入 **Bench / 基准测试**，创建测试，选择可用且未占用的候选节点、测试镜像和每节点资源。
2. 按需选择健康、计算、网络、存储、模型或压力测试套件。模型测试还需准备匹配的镜像、数据、tokenizer 和脚本；SSH、结果共享目录等前置配置见安装手册第 12 节。
3. 打开测试详情，查看 **PrimusBench result** 中的逐套件、逐节点结果和测量值，结合日志、`report.json` 路径及 Trust 状态确认结果。任务结束但报告缺失、未生成检测项或报告未验证，都不能直接视为节点通过。
4. 根据结果选择合格节点，创建 PyTorch 任务时指定节点或排除异常节点，RayJob 使用排除节点配置；需要调整工作空间节点范围时由管理员操作。修复后重新测试，确认通过再纳入训练。

基准测试是训练前的独立检查步骤，不能把一次测试通过理解为后续所有任务会自动应用该次节点筛选结果。

## PyTorch TensorBoard

1. 训练程序启用 TensorBoard event 输出，并把事件目录放在训练容器和 TensorBoard 服务都可访问的工作空间持久化存储中。
2. 创建 PyTorch 任务时开启 TensorBoard，填写**容器内实际事件目录的绝对路径**，而不是普通文本日志文件路径。
3. 训练容器运行后，进入任务详情的 **TensorBoard** 标签页，确认目录并点击刷新启动查看。具备修改权限时可在该页调整目录。
4. 若没有曲线，检查目录挂载、读取权限和 `events.out.tfevents.*` 文件是否生成。当前任务结束后 TensorBoard 服务停止；保留 event 文件，便于后续分析。

当前 README 的 TensorBoard 用法针对 PyTorch 任务；RayJob 的训练日志和资源曲线从其自身详情查看。

## HCU / CPU 资源曲线

在 PyTorch 或 RayJob 详情进入**资源监控**，选择任务涉及的节点与时间范围，查看 HCU、CPU、系统内存等曲线。该功能依赖指标采集、VictoriaMetrics 与 Grafana 链路，按安装手册验收后使用。

这些曲线展示的是**所选节点整机遥测**，可能包含同节点其他任务和未分配设备，不表示当前训练任务独占的资源消耗。无曲线时先检查任务是否已分配节点、时间范围及采集链路。

## 集群节点后台实时监测

`node-agent` 在目标节点后台持续运行，按已启用的规则检查设备、CPU/内存、磁盘、网络等健康状态，并按集成策略上报节点条件与故障。监测不依赖用户一直打开浏览器。

安装或升级 Node Agent 时，主 Chart、`addon-runner` 镜像和 Node Agent Chart 应来自同一发布版本。安装器会检查 `primus-safe-fault` 里的故障策略，让节点和控制面按同一套规则处理故障。遇到 `live policy annotation mismatch` 时，先核对安装镜像内置的策略和线上配置，再用匹配的镜像重试。镜像配置见[安装手册](INSTALL_SOURCE.md)。

- **使用**：按安装手册第 16 节安装 integrated 模式组件，确认覆盖目标训练节点；规则与处置以现场配置为准。
- **查看**：在 **Nodes / 节点**看可用性、状态及当前任务，点击节点看详情和日志；管理员在 **Faults / 故障**看故障记录，训练异常再与任务日志关联排查。
- **后台核查**：管理员可执行下面的只读命令；节点健康监测和训练前基准测试应配合使用。

```bash
kubectl -n primus-safe get daemonset primus-safe-node-agent
kubectl -n primus-safe get pods -o wide
kubectl get nodes
NODE=my-node-name
kubectl describe node "$NODE"
kubectl get faults.hygon.com
```

## 示例来源与许可证

[训练示例](docs/examples/)在 `pytorchjob/` 和 `rayjob/` 子目录中分别提供Megatron、Slime 和 verl 的页面 Entrypoint 参考及终端 YAML，另附 Slime 和 verl 的启动脚本。示例包含现场镜像、账号标识和共享路径，使用前按本文修改副本。示例 YAML 均为 `maxRetry: 0`，重启次数请按需自行修改。

本项目基于 Advanced Micro Devices 上游 Primus-SaFE 进行海光适配，采用 **Apache License 2.0**，详见 [LICENSE](LICENSE)。
