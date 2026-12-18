# HCU 集群多 IB/RDMA 资源

Primus-SaFE 不再使用 NodeFlavor 中的单一 `rdma/hca: 4k` 配额。Resource Manager 从真实 Kubernetes Node 的 `status.allocatable` 同步所有符合配置前缀的正数扩展资源；默认前缀为 `rdma/`，因此 SHCA 和 MLNX Device Plugin 发布的资源名都可被动态识别。

## 配置

在 Helm values 中配置允许发现的 Kubernetes 扩展资源前缀：

```yaml
net:
  rdma_resource_prefixes:
    - rdma/
```

该配置会同时渲染到 apiserver、webhooks、resource-manager 和 job-manager。前缀为空或不是合法的 Kubernetes 扩展资源前缀时，组件拒绝启动；集群暂时没有 RDMA 资源不会影响 Primus-SaFE 安装和其他功能。

HCU 的 Kubernetes GPU 资源名为 `hygon.com/hcu`。生产资源统计和 NodeFlavor 校验不再把 `hygon.com/hcu` 或 `nvidia.com/gpu` 当作可调度 GPU。

## 创建训练任务

Training 创建页会根据工作空间、NodeFlavor、指定/排除节点、标签和亲和性查询候选节点，并列出所有候选节点共同具有的 IB/SHCA 资源：

- 默认选择全部共同资源；也可以选择子集。
- Master 和所有 GPU Worker 使用完全相同的资源名集合。
- 每个 GPU Pod 对每个选中资源的 `requests` 和 `limits` 都固定为整数 `1`。
- `1k`、`500` 等是节点可供调度的逻辑容量，不是网卡数量，也不会作为单个 Pod 的申请量。
- CPU-only 容器和 sidecar 不申请 RDMA 资源。
- 选择“仅使用 TCP”时不会申请 RDMA 资源。

多节点 GPU 任务没有共同资源时，创建会被拒绝，并提示检查 RDMA Device Plugin、节点 `allocatable` 或改用 TCP。准入、管理面调度和创建 Kubernetes 对象前会重复校验，避免资源发生变化后生成永远无法调度的 Pod。

查看节点实际发布的资源：

```bash
kubectl get nodes -o custom-columns='NODE:.metadata.name,HCU:.status.allocatable.hygon\.com/hcu,RDMA:.status.allocatable'
kubectl get node <节点名> -o json | jq '.status.allocatable | with_entries(select(.key | startswith("rdma/")))'
```

## 旧 NodeFlavor 字段

已有 NodeFlavor 的 `rdma/hca` 值只作为历史数据保留，运行时完全忽略；新建或普通编辑不允许增加或改变 RDMA 字段。可选清理流程先生成只读、带集群 UID 的密封计划，再显式确认执行：

```bash
cd SaFE
bash scripts/cleanup-legacy-nodeflavor-rdma.sh \
  --plan-out /绝对路径/nodeflavor-rdma-cleanup.json

PLAN=/绝对路径/nodeflavor-rdma-cleanup.json
CLUSTER_UID=$(kubectl get namespace kube-system -o jsonpath='{.metadata.uid}')
PLAN_SHA256=$(sha256sum "$PLAN" | awk '{print $1}')
bash scripts/cleanup-legacy-nodeflavor-rdma.sh \
  --plan "$PLAN" \
  --confirm-cluster-uid "$CLUSTER_UID" \
  --confirm-plan-sha256 "$PLAN_SHA256"
```

脚本只删除计划中精确匹配、UID 和 resourceVersion 未变化的 `rdma/*` NodeFlavor 字段，不修改 CPU、HCU、内存、磁盘及其他扩展资源。

## 升级注意事项

本变更涉及 Workload/Node CRD、apiserver、webhooks、resource-manager、job-manager 和 safe-web，必须使用同一版本整体升级。旧的已结束任务只读保留；旧的活动任务不能原地转换，需要停止后按当前页面重新创建。Helm 安装本身不依赖 RDMA Device Plugin 已经就绪。
