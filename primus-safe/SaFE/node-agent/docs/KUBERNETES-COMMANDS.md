# Kubernetes 命令手册

本文整理本次 HCU 集群排障、Primus-SaFE 部署、Volcano、Standalone Node Agent 和 Integrated Node Agent 使用过的 Kubernetes/Helm 相关命令。

## 1. 使用约定

命令标记：

- **只读**：仅查询集群，不修改资源。
- **写入**：创建、更新或重启资源。
- **删除**：删除资源或清理状态，执行前必须确认集群和对象。

开始操作前建议统一定义：

```bash
export NAMESPACE=primus-safe
export SELECTOR='hygon.com/hcu=true'
export MODULE_ROOT=/path/to/code/primus-safe/SaFE/node-agent
export CLUSTER_UID=$(kubectl get namespace kube-system -o jsonpath='{.metadata.uid}')
```

`CLUSTER_UID` 是当前 Kubernetes 集群中 `kube-system` Namespace 的 UID。卸载、清理和释放 mode-lock 时用它作为人工确认值，防止在错误集群执行操作。

## 2. 集群与节点基础检查

### 2.1 查看当前 kubectl 上下文（只读）

```bash
kubectl config current-context
kubectl cluster-info
```

确认命令实际连接的是预期集群。

### 2.2 查看 Namespace（只读）

```bash
kubectl get namespace
kubectl get namespace primus-safe
kubectl get namespace kube-system -o jsonpath='{.metadata.uid}'; echo
```

最后一条获取清理命令使用的集群确认 UID。

### 2.3 查看节点（只读）

```bash
kubectl get nodes -o wide
kubectl get nodes -l 'hygon.com/hcu=true' -o wide
kubectl describe node m09r2n09
```

分别查看全部节点、Node Agent 目标节点和单个节点详情。

### 2.4 标记 HCU 节点（写入）

```bash
kubectl label node m09r2n09 hygon.com/hcu=true --overwrite
kubectl label node m09r2n10 hygon.com/hcu=true --overwrite
kubectl label node m09r2n11 hygon.com/hcu=true --overwrite
```

Node Agent 只部署到带有 `hygon.com/hcu=true` 标签的节点。

### 2.5 查看节点容量与可分配资源（只读）

```bash
kubectl get node m09r2n09 -o json | jq '{capacity:.status.capacity,allocatable:.status.allocatable}'
kubectl get node m09r2n10 -o json | jq '{capacity:.status.capacity,allocatable:.status.allocatable}'
kubectl get node m09r2n11 -o json | jq '{capacity:.status.capacity,allocatable:.status.allocatable}'
```

用于核对 CPU、内存、Pod 数和 HCU 扩展资源是否被 kubelet 正确上报。

## 3. 通用资源查看与日志命令

### 3.1 查看工作负载（只读）

```bash
kubectl -n primus-safe get deployment,statefulset,daemonset,service,pod,pvc -o wide
kubectl -n primus-safe get pods -o wide
```

用于快速了解 Primus-SaFE Namespace 中各组件状态。

### 3.2 查看对象详细信息（只读）

```bash
kubectl -n primus-safe describe pod <Pod名称>
kubectl -n primus-safe describe daemonset primus-safe-node-agent
kubectl -n primus-safe describe deployment primus-safe-resource-manager
```

主要查看调度失败、挂载失败、镜像拉取失败、探针失败和事件信息。

### 3.3 查看事件（只读）

```bash
kubectl -n primus-safe get events --sort-by=.metadata.creationTimestamp
kubectl get events -A --sort-by=.metadata.creationTimestamp
```

用于定位 Pod 创建、调度、拉取镜像、挂载和 Webhook 错误。

### 3.4 查看日志（只读）

```bash
kubectl -n primus-safe logs <Pod名称> --tail=200
kubectl -n primus-safe logs <Pod名称> --previous --tail=200
kubectl -n primus-safe logs -f <Pod名称>
```

- 第一条查看当前容器日志。
- 第二条查看容器上一次重启前的日志。
- 第三条持续跟踪日志。

## 4. Volcano Job 与 Admission Webhook

### 4.1 创建和查看 Volcano Job

```bash
kubectl apply -f volcano_train.yaml
kubectl get jobs.batch.volcano.sh -A
kubectl describe job.batch.volcano.sh <Job名称> -n <Namespace>
kubectl get pods -n <Namespace> -o wide
kubectl delete -f volcano_train.yaml
```

用于创建、查看和删除申请三个节点、每节点八张卡的 Volcano Job。

### 4.2 排查 Volcano Admission `no route to host`（只读）

```bash
kubectl -n volcano-system get deployment,pod,service,endpoints -o wide
kubectl -n volcano-system get service volcano-admission-service -o yaml
kubectl -n volcano-system get endpoints volcano-admission-service -o yaml
kubectl -n volcano-system get pods -o wide
kubectl get mutatingwebhookconfiguration -o name | grep volcano
kubectl get validatingwebhookconfiguration -o name | grep volcano
kubectl -n volcano-system logs deployment/volcano-admission --tail=200
```

这些命令分别检查 Admission Pod、Service、Endpoint、Webhook 配置和服务日志。Volcano 安装在哪台控制节点不是问题本身；API Server 必须能够访问 Admission Service 对应的 Pod IP。

如需重启 Admission Deployment，先用 `get deployment` 确认真实名称，再执行（写入）：

```bash
kubectl -n volcano-system rollout restart deployment/<Volcano-Admission-Deployment名称>
kubectl -n volcano-system rollout status deployment/<Volcano-Admission-Deployment名称> --timeout=300s
```

## 5. `hygon-ft` Namespace 一直 Terminating

### 5.1 查看 Namespace 删除状态（只读）

```bash
kubectl get namespace hygon-ft
kubectl get namespace hygon-ft -o json | jq '{phase:.status.phase,finalizers:.spec.finalizers,conditions:.status.conditions}'
```

用于确认是否被 Finalizer、API discovery 或残留资源阻塞。

### 5.2 查看 Namespace 中残留资源（只读）

```bash
kubectl api-resources --verbs=list --namespaced=true -o name | \
  xargs -n1 kubectl get -n hygon-ft --ignore-not-found
```

遍历所有可列出的 namespaced 资源，找出普通 `kubectl get all` 看不到的残留对象。

### 5.3 删除已确认的 `hygon-ft` 组件（删除）

```bash
kubectl -n hygon-ft delete service ft-operator ft-webhook
kubectl -n hygon-ft delete secret ft-webhook-tls
kubectl -n hygon-ft delete configmap nodehealth-config
kubectl -n hygon-ft delete serviceaccount ft-operator ft-webhook nodehealth-agent
kubectl wait --for=delete namespace/hygon-ft --timeout=120s
```

这些是本次清理过的具体资源。资源不存在时出现 `NotFound` 可以忽略。

### 5.4 强制清空 Namespace Finalizer（高风险删除）

仅当已确认 Namespace 中没有需要保留的资源，并且正常删除持续失败时使用：

```bash
kubectl get namespace hygon-ft -o json | \
  jq '.spec.finalizers=[]' | \
  kubectl replace --raw '/api/v1/namespaces/hygon-ft/finalize' -f -
```

这可能留下孤儿资源，不能作为常规卸载方式。

## 6. 完整 Primus-SaFE 部署

### 6.1 Helm 和集群预检（只读）

```bash
helm version
kubectl version
helm list -A
helm list -n primus-safe
```

检查 Helm、kubectl 和现有 Release，避免重复部署同名组件。

### 6.2 完整安装（写入）

```bash
cd /path/to/code/primus-safe/SaFE/bootstrap
bash install.sh
```

`bootstrap/install.sh` 按步骤安装 PGO、数据库、Primus-SaFE 控制面、resource-manager 和数据面。选择安装 Node Agent 时，会调用 Integrated Node Agent 安装流程。

只重新执行数据面和 Integrated Node Agent 步骤：

```bash
cd /path/to/code/primus-safe/SaFE/bootstrap
bash install.sh --step 7
```

### 6.3 查看 Helm Release（只读）

```bash
helm status primus-safe -n primus-safe
helm status node-agent -n primus-safe
helm get values primus-safe -n primus-safe
helm get values node-agent -n primus-safe
helm get manifest node-agent -n primus-safe
```

分别查看 Release 状态、实际 values 和已渲染清单。

### 6.4 检查主要组件（只读）

```bash
kubectl -n primus-safe get deployment primus-safe-apiserver
kubectl -n primus-safe get deployment primus-safe-job-manager
kubectl -n primus-safe get deployment primus-safe-resource-manager
kubectl -n primus-safe get deployment primus-safe-webhooks
kubectl -n primus-safe get deployment primus-safe-web
kubectl -n primus-safe get statefulset
kubectl -n primus-safe get pod -o wide
```

用于确认 API Server、Job Manager、Resource Manager、Webhooks、Web 和数据库组件状态。

## 7. Standalone Node Agent

Standalone 模式由 Node Agent 自己维护 Condition、`value=primus-node-agent` 的 taint 和可选 Webhook。

### 7.1 安装前检查

```bash
kubectl get namespace primus-safe
kubectl get nodes -l 'hygon.com/hcu=true' -o wide
kubectl auth can-i patch nodes
kubectl auth can-i patch nodes/status
kubectl auth can-i create daemonsets.apps -n primus-safe
```

检查 Namespace、目标节点和当前身份所需权限。

### 7.2 安装（写入）

```bash
cd /path/to/code/primus-safe/SaFE/node-agent/deploy/standalone

bash install.sh --env "$PWD/node-agent.env" --dry-run
bash install.sh --env "$PWD/node-agent.env"
```

`--dry-run` 只执行预检和渲染，不写 mode-lock、Secret、ConfigMap、RBAC 或 DaemonSet。

启用 Webhook：

```bash
bash install.sh \
  --env "$PWD/node-agent.env" \
  --webhook-env "$PWD/webhook.env"
```

没有传 `--webhook-env` 时不启用 Webhook。

### 7.3 查看状态（只读）

```bash
bash status.sh --env "$PWD/node-agent.env"

kubectl -n primus-safe get daemonset primus-safe-node-agent
kubectl -n primus-safe get pods \
  -l app.kubernetes.io/name=primus-safe-node-agent -o wide
kubectl -n primus-safe logs \
  -l app.kubernetes.io/name=primus-safe-node-agent \
  -c node-agent --tail=200 --prefix=true
```

`status.sh` 同时汇总 mode-lock、Pod、Condition、taint 和共享持久状态。

### 7.4 默认卸载（删除）

第一次执行只生成删除计划：

```bash
bash uninstall.sh --env "$PWD/node-agent.env"
```

确认计划后执行：

```bash
bash uninstall.sh \
  --env "$PWD/node-agent.env" \
  --confirm "$CLUSTER_UID"
```

默认只删除 Node Agent 的 DaemonSet、ConfigMap、Secret、ServiceAccount、ClusterRole 和 ClusterRoleBinding；保留 Condition、taint、mode-lock、Namespace 和共享日志。

### 7.5 清理 Node Agent 自有 Condition 和 taint（删除）

必须先确保 Node Agent DaemonSet/Pod 已停止：

```bash
bash cleanup-state.sh --dry-run
bash cleanup-state.sh --confirm "$CLUSTER_UID"
```

该脚本只清理 `Reason=PrimusNodeAgentCheckFailed` 的 Condition，以及 `value=primus-node-agent` 的 taint。不要手写宽泛的 `kubectl patch node`。

### 7.6 完全释放 Standalone mode-lock（删除）

```bash
OLD_STATE_ROOT=$(sed -n 's/^HOST_STATE_ROOT=//p' node-agent.env)

bash release-mode-lock.sh \
  --env "$PWD/node-agent.env" \
  --dry-run \
  --confirm-absent-state-root "$OLD_STATE_ROOT"

bash release-mode-lock.sh \
  --env "$PWD/node-agent.env" \
  --confirm "$CLUSTER_UID" \
  --confirm-absent-state-root "$OLD_STATE_ROOT"
```

只有在 DaemonSet/Pod 已停止且持久事务门禁通过时才会释放 fencing 注解。

## 8. Integrated Node Agent 单独安装

Integrated 模式只维护 NodeCondition；resource-manager 根据 Condition 生成 Fault，并依据 `fault.yaml` 管理 taint。

### 8.1 定义安装参数

```bash
export MODULE_ROOT=/path/to/code/primus-safe/SaFE/node-agent
export NAMESPACE=primus-safe
export SELECTOR='hygon.com/hcu=true'
export IMAGE='primus-safe/node-agent:sha256-82b9e89fc0e4'
export CLUSTER_UID=$(kubectl get namespace kube-system -o jsonpath='{.metadata.uid}')

mkdir -p \
  "$MODULE_ROOT/logs-integrated" \
  "$MODULE_ROOT/journals-integrated"
```

离线模式要求三个目标节点已经加载同一个 `$IMAGE`。

### 8.2 Resource Manager Canary（写入后自动恢复）

```bash
export CANARY="$MODULE_ROOT/journals-integrated/resource-manager-canary-990-$(date +%Y%m%dT%H%M%S).json"

bash "$MODULE_ROOT/deploy/integrated/prove-resource-manager.sh" \
  --namespace "$NAMESPACE" \
  --selector "$SELECTOR" \
  --output "$CANARY" \
  --confirm "$CLUSTER_UID"

export CANARY_SHA="sha256:$(sha256sum "$CANARY" | awk '{print $1}')"
```

Canary 临时创建 `primus-safe.990` Condition，验证 resource-manager 能创建并恢复 `monitorId=990`、`action=""` 的 Fault。实时 Condition 和 Fault 会被删除，页面可能保留历史记录。

### 8.3 安装 Integrated Node Agent（写入）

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
  --rdma-name 'rdma/hca' \
  --canary-receipt "$CANARY" \
  --canary-receipt-digest "$CANARY_SHA"
```

安装器会自动验证目标节点镜像、mode-lock、配置摘要、resource-manager 和首轮 59 项检测结果。首轮通过后立即返回，不再强制等待第二轮 880 秒。

### 8.4 安装后检查（只读）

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

三个 Pod 应全部 `Running/Ready`，并报告相同配置 revision、policy digest 和二进制版本。

### 8.5 临时卸载 Integrated Node Agent（删除）

```bash
helm uninstall node-agent -n primus-safe --wait --timeout 10m

kubectl -n primus-safe wait \
  --for=delete daemonset/primus-safe-node-agent \
  --timeout=300s
```

这会卸载 Helm Release，但保留 mode-lock、Condition、Fault、日志和持久状态，便于重新安装。

### 8.6 完全退出 Integrated mode-lock（删除）

先完成 Helm 卸载并确认 Node Agent Pod 为零，然后执行：

```bash
bash "$MODULE_ROOT/deploy/integrated/release-mode-lock.sh" \
  --namespace primus-safe \
  --state-root "$MODULE_ROOT/logs-integrated" \
  --dry-run

bash "$MODULE_ROOT/deploy/integrated/release-mode-lock.sh" \
  --namespace primus-safe \
  --state-root "$MODULE_ROOT/logs-integrated" \
  --confirm "$CLUSTER_UID"
```

## 9. Node Agent 检测结果与故障状态

### 9.1 查看所有 Node Agent Condition（只读）

```bash
kubectl get nodes -o json | jq '
  [.items[] |
    .metadata.name as $node |
    .status.conditions[]? |
    select(.type | startswith("primus-safe.")) |
    {node:$node,type,status,reason,message,lastTransitionTime}
  ]'
```

Condition 不存在表示最近一次有效检查为健康；`status=True` 表示当前活动故障。

### 9.2 查看 Condition 和 Node Agent 自有 taint（只读）

```bash
kubectl get nodes -o json | jq '.items[] | {
  node:.metadata.name,
  conditions:[.status.conditions[]? | select(.type|startswith("primus-safe."))],
  taints:[.spec.taints[]? | select(.value=="primus-node-agent")]
}'
```

Standalone 只有明确配置 `action: taint` 的故障才添加 `value=primus-node-agent` 的 taint。Integrated 的 taint 由 resource-manager 管理。

### 9.3 查看 Fault（只读）

```bash
kubectl get faults
kubectl get faults -o wide
kubectl get faults -o json | jq '.items[] | {
  name:.metadata.name,
  uid:.metadata.uid,
  monitorId:.spec.monitorId,
  node:.spec.node.adminName,
  action:.spec.action,
  message:.spec.message
}'
```

Fault 是 Integrated 模式中 resource-manager 根据 NodeCondition 创建的上层故障对象。

### 9.4 检查 Canary 990 是否已经恢复（只读）

```bash
kubectl get nodes -o json | jq -c '
  [.items[] |
    {node:.metadata.name,
     conditions:[.status.conditions[]?|select(.type=="primus-safe.990")]} |
    select(.conditions|length>0)]'

kubectl get faults -o json | jq -c '
  [.items[] |
    select((.spec.monitorId//"")=="990") |
    {name:.metadata.name,uid:.metadata.uid,node:.spec.node.adminName}]'
```

正常结果都应为 `[]`。页面中的 990 通常只是已经恢复的历史 Canary 记录。

## 10. Node Agent Pod 排障

### 10.1 检查 DaemonSet rollout（只读）

```bash
kubectl -n primus-safe rollout status \
  daemonset/primus-safe-node-agent --timeout=300s

kubectl -n primus-safe get daemonset primus-safe-node-agent \
  -o custom-columns=NAME:.metadata.name,DESIRED:.status.desiredNumberScheduled,READY:.status.numberReady,UPDATED:.status.updatedNumberScheduled,AVAILABLE:.status.numberAvailable
```

确认期望、Ready、Updated 和 Available 数量一致。

### 10.2 查看每个 Pod 所在节点（只读）

```bash
kubectl -n primus-safe get pods \
  -l app.kubernetes.io/name=primus-safe-node-agent \
  -o custom-columns=NAME:.metadata.name,NODE:.spec.nodeName,READY:.status.containerStatuses[0].ready,PHASE:.status.phase
```

### 10.3 查看三个 Pod 聚合日志（只读）

```bash
kubectl -n primus-safe logs \
  -l app.kubernetes.io/name=primus-safe-node-agent \
  -c node-agent \
  --tail=200 \
  --prefix=true
```

`monitors=59`、相同 revision 和相同 policy digest 表示三个 Pod 加载了同一配置。

### 10.4 进入 Pod 检查（只读）

```bash
kubectl -n primus-safe exec -it <Node-Agent-Pod名称> -c node-agent -- bash
```

仅用于诊断，不要在 Pod 中编辑持久状态、FSM、pending observation 或 WAL。

### 10.5 查看 IOMMU 数据源（只读）

```bash
kubectl -n primus-safe exec <Node-Agent-Pod名称> -c node-agent -- \
  sh -c 'dmesg -T | grep "iommu: Default" || true'

kubectl -n primus-safe exec <Node-Agent-Pod名称> -c node-agent -- \
  sh -c 'journalctl -k --no-pager | grep "iommu: Default" || true'
```

`sys_iommu_202.sh` 应在 `journalctl` 未命中时继续检查 `dmesg`，任一数据源命中即判定健康。

### 10.6 查看 DNS 模式与解析结果（只读）

```bash
kubectl -n primus-safe get daemonset primus-safe-node-agent \
  -o jsonpath='{.spec.template.spec.dnsPolicy}'; echo

kubectl -n primus-safe exec <Node-Agent-Pod名称> -c node-agent -- cat /etc/resolv.conf

kubectl -n primus-safe exec <Node-Agent-Pod名称> -c node-agent -- \
  getent hosts open.feishu.cn
```

Standalone 当前使用与宿主机一致的 DNS 模式。不能为了 Node Agent 告警修改集群 CoreDNS。

## 11. Primus-SaFE 页面访问

### 11.1 查找 Web Service 和 NodePort（只读）

```bash
kubectl -n primus-safe get service primus-safe-web -o wide
kubectl -n primus-safe get service primus-safe-web \
  -o jsonpath='{.spec.ports[*].nodePort}'; echo
```

### 11.2 从本机建立 SSH 隧道

这不是 Kubernetes 命令，但用于访问 NodePort：

```powershell
ssh -N -L 38080:10.211.9.29:32494 -p 40532 zhaoyu@42.228.13.157
```

然后浏览器访问：

```text
http://127.0.0.1:38080/
```

## 12. 清理旧 Primus-SaFE 运行组件

该流程会变更和删除集群资源，默认保留数据、CRD、Namespace 和公共基础设施。

### 12.1 生成清理计划（只读规划）

```bash
cd /path/to/code/primus-safe/SaFE/node-agent/deploy/maintenance

bash cleanup-existing-primus-safe.sh \
  --namespace primus-safe \
  --output-dir /path/to/node-agent-cleanup-audit
```

### 12.2 按密封计划清理（删除）

```bash
bash cleanup-existing-primus-safe.sh \
  --plan /path/to/node-agent-cleanup-audit/<集群UID>/<计划目录> \
  --confirm '<kube-system UID>'
```

不要绕过计划直接批量 `kubectl delete`；清理脚本会检查 Helm ownership、UID、ResourceVersion、ownerReference 和工作负载边界。

## 13. 常用资源删除命令及注意事项

### 13.1 删除单个 Pod（写入）

```bash
kubectl -n primus-safe delete pod <Pod名称>
```

Deployment/DaemonSet/StatefulSet 管理的 Pod 会自动重建。不能用删除 Pod 代替正式卸载。

曾用于清理临时状态重置 Pod：

```bash
kubectl -n primus-safe delete pod primus-node-agent-state-reset --ignore-not-found
```

### 13.2 删除旧 Consumer Gate ConfigMap（删除）

升级到已经移除 Consumer Gate 的版本，并确认新 Node Agent Pod 正常后：

```bash
kubectl -n primus-safe delete configmap \
  primus-safe-node-agent-consumer-ready \
  --ignore-not-found
```

### 13.3 不推荐的操作

不要直接执行以下类型的宽泛命令：

```text
kubectl delete all --all -n primus-safe
kubectl delete namespace primus-safe
kubectl patch node ... 手工删除所有 primus-safe.* Condition
kubectl patch node ... 手工删除所有 fencing 注解
```

原因是可能删除数据库、PVC、其他 Primus-SaFE 模块、非 Node Agent 状态或仍在使用的 mode-lock。

## 14. 推荐的日常检查顺序

```bash
# 1. 确认集群
kubectl config current-context
kubectl get nodes -l 'hygon.com/hcu=true' -o wide

# 2. 确认 Node Agent 工作负载
kubectl -n primus-safe get daemonset primus-safe-node-agent
kubectl -n primus-safe get pods \
  -l app.kubernetes.io/name=primus-safe-node-agent -o wide

# 3. 查看启动和运行日志
kubectl -n primus-safe logs \
  -l app.kubernetes.io/name=primus-safe-node-agent \
  -c node-agent --tail=200 --prefix=true

# 4. 查看当前活动 Condition
kubectl get nodes -o json | jq '
  [.items[] |
    .metadata.name as $node |
    .status.conditions[]? |
    select(.type | startswith("primus-safe.")) |
    {node:$node,type,status,reason,message,lastTransitionTime}
  ]'

# 5. Integrated 模式查看 Fault
kubectl get faults -o wide

# 6. 查看近期事件
kubectl -n primus-safe get events --sort-by=.metadata.creationTimestamp
```

以上顺序先确认连接和工作负载，再查看日志、故障状态和 Kubernetes 事件，能够覆盖大多数 Node Agent 日常排障场景。
