# Node Agent 独立架构与兼容契约

Node Agent 是一套源码、一个镜像、两种互斥部署形态。它只把“当前活动的脚本故障”作为稳定北向接口写到 Kubernetes Node：

```text
脚本退出 1并达到阈值
  -> Type=primus-safe.<ID>, Status=True
  -> Reason=PrimusNodeAgentCheckFailed

后续明确退出0
  -> 删除同 Type+Reason Condition（健康由不存在表示）
```

退出2、无法启动、超时、信号或其他异常退出是 unknown：只写执行异常日志，不新增/清除 Condition，不发故障/恢复告警；已经成立的故障与 taint 保留，未达阈值 streak重置。只有后续明确0可以恢复。

standalone读取同一 generation 的 `monitors.yaml` 与 `fault-policy.yaml`。所有检查都可产生 Condition；只有 policy明确 `action: taint` 时才维护 `{key: primus-safe.<ID>, value: primus-node-agent, effect: NoSchedule}`。恢复只删这一精确三元组。Webhook也只在 standalone初始化。

integrated产生同样 Type/Status/Message/Reason，但不直接写 taint、不初始化Webhook；resource-manager仍按现有 Type契约创建 Fault、执行原版 taint并处理恢复，Reason不是resource-manager的所有权边界。

每次 Node mutation都重新读取 cluster anchor和本 Node local fence，并使用 resourceVersion冲突控制。anchor采用独立键 `anchor-mode/anchor-lock-token/anchor-cluster-uid/anchor-node-uid`，本地 fence采用 `mode/lock-token/cluster-uid`，因此anchor Node即使也是HCU目标，仍可先释放本地 fence、最后释放anchor。任一不匹配会 fail-closed：停止新检测结果和Node写入、readiness失败，但不猜测健康或清理旧状态。

每节点持久状态包括 `fsm/<ID>.json`、`state-transition.wal`、执行异常日志，以及standalone可选Webhook outbox/pending/dead-letter。故障按 `prepared -> condition-applied -> taint-applied -> committed`；恢复按 `prepared -> taint-removed -> condition-removed -> committed`。notification intent在prepared阶段持久化，只有outbox/pending已fsync确认后core WAL才可回收。

配置热加载解析ConfigMap投射卷的单个 `..data` generation，校验两文件revision/digest后一次切换；旧generation执行被取消/排空，迟到结果按generation丢弃。配置非法保留上一有效版本。destructive语义变化只能在DaemonSet停止并通过持久状态门禁后人工执行。
