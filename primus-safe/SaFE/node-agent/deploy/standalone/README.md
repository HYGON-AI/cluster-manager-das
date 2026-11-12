# Primus Node Agent standalone 使用说明

standalone 是不依赖 Helm、Fault CRD 和 resource-manager 的独立节点检测工具。

- 只部署到带有 `hygon.com/hcu=true` 标签的节点。
- 每个检查脚本定时运行，并把当前活动故障写入 NodeCondition。
- 只有 `fault-policy.yaml` 明确配置 `action: taint` 的检查才添加 `NoSchedule` taint。
- 可选使用 HTTP Webhook 对接飞书、钉钉或其他告警服务。
- namespace、节点标签、共享状态根目录和镜像分发由管理员准备。

## 1. 构建镜像

在任意安装了 Docker、能够访问软件源的 Linux 节点执行一次：

```bash
cd SaFE/node-agent
bash deploy/standalone/build-bundle.sh
```

默认配置：

- builder：`golang:1.25.5`
- runtime：`ubuntu:22.04`
- APT：阿里云 Ubuntu 镜像源
- Go：`goproxy.cn`
- 输出目录：`SaFE/node-agent/build-output/`

指定输出目录：

```bash
bash deploy/standalone/build-bundle.sh \
  --output-dir /path/to/images
```

集群有内网源时可临时覆盖：

```bash
APT_MIRROR=http://apt.example.internal/ubuntu/ \
GOPROXY=http://goproxy.example.internal,direct \
bash deploy/standalone/build-bundle.sh --output-dir /path/to/images
```

脚本不限制构建节点、集群名称或项目绝对路径。基础镜像本地不存在时会自动拉取；构建时校验 Go 1.25.5、Ubuntu 22.04 和 x86-64，并把实际 Image ID 纳入构建身份。最终只交付：

```text
primus-node-agent-<12位构建标识>.tar
```

## 2. 修改检测脚本

唯一有效脚本目录是：

```text
pkg/monitors/scripts/
```

修改时必须遵守：

1. 文件名保持 `<名称>_<三位ID>.sh`，ID 与 `config/monitors.yaml` 一致。
2. 返回 `0` 表示健康；返回 `1` 表示检测到故障；返回 `2` 表示工具缺失、权限不足或脚本无法完成检查。
3. 返回 `2`、超时或信号终止只写执行异常日志，不创建/恢复 Condition，不处理 taint。
4. 新增或删除脚本时同步修改：
   - `config/monitors.yaml`：开关、周期、超时、连续失败次数和参数。
   - `config/fault-policy.yaml`：是否启用；只有确定导致节点不可调度的硬故障才能配置 `action: taint`。
   - `docs/script-runtime-contract.json` 和 `docs/SCRIPT-RUNTIME-CONTRACT.md`：宿主机 namespace、命令来源及缺失命令语义。
5. 脚本进入的宿主机 namespace 必须与 runtime contract 完全一致，否则安装预检会拒绝。

同步 Chart 内置配置并验证：

```bash
python3 hack/config_tool.py \
  --write-chart-catalog charts/node-agent/files/monitors.yaml \
  --write-chart-policy charts/node-agent/files/fault-policy.yaml

bash hack/verify.sh
```

修改源码或脚本后必须重新构建 tar，并把同一个 tar 加载到所有目标节点。

## 3. 加载镜像

每个目标节点执行一次。Docker/CRI-Dockerd 使用 `docker`：

```bash
bash deploy/standalone/load-image.sh \
  --tar /path/to/primus-node-agent-<hash>.tar \
  --runtime docker
```

containerd 使用：

```bash
bash deploy/standalone/load-image.sh \
  --tar /path/to/primus-node-agent-<hash>.tar \
  --runtime nerdctl
```

三个节点必须加载同一个 tar。

## 4. 安装

### 4.1 准备集群

```bash
kubectl create namespace primus-safe                    # 已存在则忽略
kubectl label node <节点名> hygon.com/hcu=true --overwrite
mkdir -p /path/to/shared/node-agent-state
```

共享目录必须在所有目标节点看到同一路径。安装器不创建 namespace，也不修改共享根目录本身的 owner。

### 4.2 配置

```bash
cd SaFE/node-agent/deploy/standalone
cp node-agent.env.example node-agent.env
vi node-agent.env
```

核心字段：

```ini
NAMESPACE=primus-safe
NODE_SELECTOR_KEY=hygon.com/hcu
NODE_SELECTOR_VALUE=true
IMAGE_MODE=offline
IMAGE=primus-safe/node-agent:sha256-<构建标识>
IMAGE_PULL_POLICY=IfNotPresent
HOST_STATE_ROOT=/path/to/shared/node-agent-state
RDMA_NAME=rdma/hca
```

如果 `node-agent.env` 不填写 `HOST_STATE_ROOT`，standalone 默认使用模块目录下的 `logs-standalong`；integrated 的默认目录是独立的 `logs-integrated`，两种模式不会共用状态树。

### 4.3 可选 Webhook

未传 `--webhook-env` 时，告警功能默认关闭，即使当前目录存在 `webhook.env` 也不会启用。

启用时：

```bash
cp webhook.env.example webhook.env
vi webhook.env
chmod 0600 webhook.env
```

飞书自定义机器人至少配置：

```ini
WEBHOOK_URL=https://open.feishu.cn/open-apis/bot/v2/hook/...
WEBHOOK_PROVIDER=feishu
```

### 4.4 预检和安装

```bash
bash install.sh --env "$PWD/node-agent.env" --dry-run
bash install.sh --env "$PWD/node-agent.env"
```

启用 Webhook：

```bash
bash install.sh \
  --env "$PWD/node-agent.env" \
  --webhook-env "$PWD/webhook.env"
```

重复执行安装是允许的。已有 DaemonSet 时，安装器通过当前可信 Pod 读取旧状态；新版 Agent 启动后会把每节点状态目录统一迁移为目录 `0755`、普通文件 `0644`，以后即使卸载工作负载，普通管理用户仍能读取状态并完成再次安装。

## 5. 查看状态和使用

```bash
bash status.sh --env "$PWD/node-agent.env"
kubectl -n primus-safe get pods -l app.kubernetes.io/name=primus-safe-node-agent -o wide
kubectl -n primus-safe logs -l app.kubernetes.io/name=primus-safe-node-agent -c node-agent --tail=200
```

查看 Node Condition 和自有 taint：

```bash
kubectl get nodes -o json | jq '.items[] | {
  node:.metadata.name,
  conditions:[.status.conditions[]? | select(.type|startswith("primus-safe."))],
  taints:[.spec.taints[]? | select(.value=="primus-node-agent")]
}'
```

健康检查：

```text
:18080/livez   进程存活
:18080/readyz  持久状态和检测循环可以正常工作
:18080/metrics Prometheus 指标
```

Condition 只保存当前活动故障；Condition 不存在表示最近一次有效检查为健康。`status.sh` 将时间显示为北京时间 `+08:00`。

## 6. HOST_STATE_ROOT 内容

目录结构按节点名动态生成，不硬编码节点：

| 路径 | 含义 |
|---|---|
| `<node>/node-agent.log` | Node Agent 进程日志；10 MiB 轮转，保留 5 份 |
| `<node>/execution-errors.jsonl` | 脚本返回 2、超时、信号终止和异常退出；JSON Lines 格式 |
| `<node>/fsm/<ID>.json` | 连续失败计数、当前活动状态、配置代次和 fence token |
| `<node>/pending-observation/<ID>.json` | 尚未完成提交的健康/故障观察及最新后继观察 |
| `<node>/state-transition.wal` | Condition、taint 和通知状态变更的崩溃恢复事务 |
| `<node>/node-agent.lock` | 防止同一节点出现两个状态写入者 |
| `<node>/webhook-outbox.jsonl` | 等待投递或重试的 Webhook 告警 |
| `<node>/webhook-pending.json` | outbox 满时保持顺序的待转入告警 |
| `<node>/webhook-dead-letter.jsonl*` | 超过重试期限的告警 |
| `<node>/fsm-migration-*` | 配置变更时的 FSM 迁移事务和审计记录 |

所有目录为 `0755`，所有普通文件为 `0644`：普通用户可以 `ls`、`cat`、`tail` 和复制，但不能写入、删除或重命名；Node Agent 的 root 用户继续负责写入。不要在节点状态目录中保存无关文件或密钥。启动时发现符号链接、硬链接、特殊文件、外部可写目录或非 Agent UID 所有者会拒绝启动，不执行递归 `chmod`。

## 7. 卸载和重新安装

第一次运行只展示将删除的对象：

```bash
bash uninstall.sh --env "$PWD/node-agent.env"
```

复制输出中的 kube-system UID 后确认卸载：

```bash
bash uninstall.sh \
  --env "$PWD/node-agent.env" \
  --confirm <kube-system-UID>
```

UID 确认用于防止在错误集群误删资源。默认卸载只删除 DaemonSet、ConfigMap、Webhook Secret、ServiceAccount、ClusterRole 和 ClusterRoleBinding，保留：

- namespace 和其他 Primus-SaFE 组件；
- Node 上已有 Condition、`value=primus-node-agent` taint 和 fence；
- `HOST_STATE_ROOT` 中的日志与持久状态。

因此卸载后可以直接使用相同配置重新安装：

```bash
bash install.sh --env "$PWD/node-agent.env"
```

需要清除 Node Agent 自有 Condition/taint 时，必须单独预览和确认：

```bash
bash cleanup-state.sh --dry-run
bash cleanup-state.sh --confirm <kube-system-UID>
```

执行状态清理时必须暂停 standalone 安装、升级和 CD 操作。Kubernetes 不提供跨对象事务，`workload LIST 与后续 Node patch` 之间存在不可完全消除的并发窗口；本工具用最终重扫和 Node resourceVersion CAS 缩小窗口。当前方案已接受残余风险，因此不得在清理期间启动其他 writer，失败时应停止并重新预览，而不是并发重试。

不要为了重复安装而删除 FSM、pending、WAL 或整个 `HOST_STATE_ROOT`；这些文件用于避免把未完成故障事务误判为健康。

从旧版 `0700/0600` 状态升级时，应先在旧 DaemonSet 仍运行时安装新版，让可信 Pod 完成权限迁移，再执行卸载。如果旧 DaemonSet 已经删除且普通用户无法读取旧状态，需要管理员先审查并把该状态树迁移为目录 `0755`、普通文件 `0644`，不能通过删除状态绕过门禁。

### 7.1 已卸载且旧状态根目录已被人工删除时释放 fence

只有同时满足以下条件才能使用该恢复流程：集群内已没有任何 canonical、改名或 Terminating 的 Node Agent DaemonSet/Pod；旧 `node-agent.env` 中记录的 `HOST_STATE_ROOT` 确实已被人工删除；操作者明确接受该目录中的持久事务已经不可恢复。工具不会创建伪状态目录，也不会扫描另一个空目录冒充旧状态。

先使用旧环境文件中的原路径预览：

```bash
OLD_STATE_ROOT=$(sed -n 's/^HOST_STATE_ROOT=//p' node-agent.env)
bash release-mode-lock.sh \
  --env "$PWD/node-agent.env" \
  --dry-run \
  --confirm-absent-state-root "$OLD_STATE_ROOT"
```

核对输出中的 anchor、token 和全部 local fence 后，再填写当前集群 UID：

```bash
bash release-mode-lock.sh \
  --env "$PWD/node-agent.env" \
  --confirm <kube-system-UID> \
  --confirm-absent-state-root "$OLD_STATE_ROOT"
```

脚本会在第一个 Node 修改前再次用 `lstat` 证明该精确路径仍不存在，然后先 CAS 删除所有 local fence，最后删除 anchor；路径重新出现、发现任何 Node Agent workload 或 annotation 漂移都会拒绝继续。该命令只释放 standalone fencing，不删除 Condition、taint、Fault、namespace 或其他 Primus-SaFE 资源。

## 8. 清理日志

修改 `clean.sh` 第14行镜像和第63行日志路径即可

```bash
bash clean.sh
```

清理日志完成后，可使用下面命令删除pod
```bash
kubectl delete  -n primus-safe pod  primus-node-agent-state-reset
```


## 9. 常见问题

- `execution-errors.jsonl` 为空但有 Condition：正常。该文件只记录返回 2/超时/异常；返回 1 的真实故障写 Condition 和进程日志。
- Pod `Running` 但 `Ready=false`：查看 `kubectl logs`、`readyz`、pending 和 WAL，通常表示 Agent 自身尚未完成持久事务，不等同于硬件故障。
- 修改配置后安装被拒绝：使用 `update-config.sh`，不要删除 FSM/WAL 绕过配置迁移门禁。
- 卸载后 Condition 仍存在：默认设计为保留，需要显式运行 `cleanup-state.sh`。
