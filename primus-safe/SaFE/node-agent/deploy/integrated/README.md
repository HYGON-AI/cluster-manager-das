# Integrated Node Agent 部署说明

## 1. 运行方式

Integrated 模式与完整 Primus-SaFE 配合使用：

```text
检测脚本 -> NodeCondition -> resource-manager -> Fault -> taint/页面展示
```

- 59 项检测脚本始终按配置周期执行。
- Node Agent 负责维护 `primus-safe.<ID>` NodeCondition，不直接管理 taint。
- resource-manager 根据 Fault policy 生成 Fault，并管理 taint。
- 返回 `2`、超时或异常退出只写 `execution-errors.jsonl`。
- 不启用 standalone Webhook。
- 不再使用 Consumer Gate；脚本执行和 Condition 写入不会因 ConfigMap 投影延迟停止。
- 仍保留 cluster mode-lock 和 Node fencing，禁止 standalone 与 integrated 同时运行。

## 2. 检测配置

真正生效的配置是：

```text
config/monitors.yaml       脚本、周期、超时、连续失败次数和开关
config/fault-policy.yaml   Fault 开关和 action: taint 策略
```

旧版 `values.yaml` 中的 `monitor:` 没有被 Helm 模板读取，不要重新添加。修改配置后执行：

```bash
cd /path/to/code/primus-safe/SaFE/node-agent

python3 hack/config_tool.py \
  --write-chart-catalog charts/node-agent/files/monitors.yaml \
  --write-chart-policy charts/node-agent/files/fault-policy.yaml

python3 hack/config_tool.py \
  --check-chart-config charts/node-agent/files/monitors.yaml \
  --check-chart-policy charts/node-agent/files/fault-policy.yaml
```

## 3. 随完整 Primus-SaFE 安装

编辑：

```text
/path/to/code/primus-safe/SaFE/node-agent/charts/node-agent/values.yaml
```

至少配置镜像：

```yaml
node_agent:
  image_reference: "primus-safe/node-agent:sha256-<hash>"
  image_mode: offline
  image_pull_policy: IfNotPresent
  image_pull_secret: ""

  node_selector:
    hygon.com/hcu: "true"

  rdma_name: "rdma/hca"
  log_root: "/path/to/code/primus-safe/SaFE/node-agent/logs-integrated"
  state_root: "/path/to/code/primus-safe/SaFE/node-agent/logs-integrated"
  journal_root: "/path/to/code/primus-safe/SaFE/node-agent/journals-integrated"
```

离线模式要先在每个目标节点加载同一镜像。共享 tar 文件不等于共享 Docker 镜像缓存。

完整安装：

```bash
cd /path/to/code/primus-safe/SaFE/bootstrap
bash install.sh
```

在 `install node-agent ? (y/n)` 中选择 `y`。

Primus-SaFE 已存在、只补装 Node Agent：

```bash
bash install.sh --step 7
```

Bootstrap 会自动完成 policy 校验、resource-manager canary、镜像验证、mode-lock、Helm 部署和首轮检测验收。

## 4. 单独安装 Integrated Node Agent

前提：Primus-SaFE、resource-manager 和 HCU Fault policy 已正常部署。

```bash
export MODULE_ROOT=/path/to/code/primus-safe/SaFE/node-agent
export NAMESPACE=primus-safe
export SELECTOR='hygon.com/hcu=true'
export IMAGE=primus-safe/node-agent:sha256-<hash>
export CLUSTER_UID=$(kubectl get namespace kube-system -o jsonpath='{.metadata.uid}')

mkdir -p "$MODULE_ROOT/logs-integrated" "$MODULE_ROOT/journals-integrated"
```

生成 resource-manager canary 回执：

```bash
export CANARY="$MODULE_ROOT/journals-integrated/resource-manager-canary-990.json"

bash "$MODULE_ROOT/deploy/integrated/prove-resource-manager.sh" \
  --namespace "$NAMESPACE" \
  --selector "$SELECTOR" \
  --output "$CANARY" \
  --confirm "$CLUSTER_UID"

export CANARY_SHA="sha256:$(sha256sum "$CANARY" | awk '{print $1}')"
```

安装：

```bash
bash "$MODULE_ROOT/deploy/integrated/install.sh" install \
  --namespace "$NAMESPACE" \
  --selector "$SELECTOR" \
  --chart "$MODULE_ROOT/charts/node-agent" \
  --values "$MODULE_ROOT/charts/node-agent/values.yaml" \
  --state-root "$MODULE_ROOT/logs-integrated" \
  --journal-dir "$MODULE_ROOT/journals-integrated" \
  --image "$IMAGE" \
  --image-mode offline \
  --image-pull-policy IfNotPresent \
  --canary-receipt "$CANARY" \
  --canary-receipt-digest "$CANARY_SHA"
```

安装器会自动生成 attempt ID 和临时镜像 proof，不需要用户维护 Consumer Gate 或 runtime proof 文件。

## 5. 安装后检查

```bash
helm status node-agent -n primus-safe
kubectl -n primus-safe get daemonset primus-safe-node-agent
kubectl -n primus-safe get pods \
  -l app.kubernetes.io/name=primus-safe-node-agent -o wide
kubectl -n primus-safe logs \
  -l app.kubernetes.io/name=primus-safe-node-agent \
  -c node-agent --tail=200 --prefix=true
kubectl get faults
```

安装器只等待首轮 59 项检测全部产生新鲜结果，通过后立即返回；不再强制等待第二轮 880 秒。不要同时启动第二个安装进程。

从旧 Consumer Gate 版本升级后，确认新 Pod 正常运行，再删除不再使用的旧 ConfigMap：

```bash
kubectl -n primus-safe delete configmap \
  primus-safe-node-agent-consumer-ready --ignore-not-found
```

## 6. 卸载

临时卸载、以后还要重装：

```bash
helm uninstall node-agent -n primus-safe --wait --timeout 10m
kubectl -n primus-safe wait \
  --for=delete daemonset/primus-safe-node-agent --timeout=300s
```

保留 mode-lock 和 `logs-integrated`，以后可以直接重装。

完全退出 integrated：先卸载 Helm release 并确认 Node Agent Pod 为零，再执行：

```bash
export MODULE_ROOT=/path/to/code/primus-safe/SaFE/node-agent
export CLUSTER_UID=$(kubectl get namespace kube-system -o jsonpath='{.metadata.uid}')

bash "$MODULE_ROOT/deploy/integrated/release-mode-lock.sh" \
  --namespace primus-safe \
  --state-root "$MODULE_ROOT/logs-integrated" \
  --dry-run

bash "$MODULE_ROOT/deploy/integrated/release-mode-lock.sh" \
  --namespace primus-safe \
  --state-root "$MODULE_ROOT/logs-integrated" \
  --confirm "$CLUSTER_UID"
```

不会自动删除 namespace、CRD、Primus-SaFE、数据库、PVC、Fault、已有 Condition、taint 或持久日志。

## 7. 日志与状态

```text
logs-integrated/<node>/
├── node-agent.log             进程日志
├── execution-errors.jsonl     返回 2、超时和异常退出记录
├── fsm/                       每项检查的最近有效状态
├── pending-observation/       待提交的检测结果
├── state-transition.wal       Condition 事务日志
└── node-agent.lock            单进程写锁
```

不要手工编辑或删除 FSM、pending observation、WAL 或 lock 文件。
