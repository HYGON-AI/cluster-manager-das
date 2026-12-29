# 安全与运维边界

本次按已确认决策保留原Node Agent的privileged、hostPID、宿主机设备/系统目录挂载和cluster-wide Node更新权限，以满足HCU、RDMA、内核、systemd和磁盘检测。安装器不修改宿主机工具、共享根目录owner/mode或系统服务；Node Agent 只精确设置自身节点目录和两类可公开日志的 mode，绝不递归修改。`hy-smi`、`shcacli`等厂商工具缺失/不可执行时必须归类为unknown执行异常。

这个权限模型不是最小权限：被攻陷的Pod可能影响宿主机或整个集群。Node名Downward API、自节点写入检查、不可变镜像、精确Condition/taint所有权和fencing主要降低误操作与并发风险，不能防御持有Node patch权限的恶意管理员。probe/writer拆分和admission收权属于后续加固。

敏感信息边界：

- `webhook.env`仅本地0600文件，已被模块`.gitignore`排除；不source、不eval。
- Pod通过只读Secret文件读取Webhook值，没有Secret API权限。
- 日志不记录环境变量、Token或原始敏感argv；参数缺少敏感度元数据时默认脱敏。
- klog进程日志以单次severity输出同时写入轮转文件和Pod stderr，保留`kubectl logs`能力且避免WARNING/ERROR因多severity sink重复。
- 每节点完整状态树的目录为 `0755`、普通文件为 root 创建的 `0644`，供非 root 用户只读、检查和复制；写入、删除和重命名仍只允许 owner。内容包括进程/执行异常日志、FSM、pending observation、transition WAL、Webhook outbox/pending/dead-letter 和 `node-agent.lock`。这些状态包含节点故障详情和 fence token，因此共享存储的读取权限边界必须由管理员接受，不得在该目录混放无关数据或密钥。
- 启动迁移先验证整棵当前节点状态树，再逐项重验并修改权限；符号链接、特殊文件、硬链接、非 Agent UID 所有者及组/其他用户可写目录会导致启动失败。实现不调用递归 `chmod`，也不访问其他节点或共享根目录的其他内容。当前 DaemonSet 以 UID 0 运行；启用 root-squash 的存储需要管理员提供满足相同所有权契约的兼容路径。
- HTTP重定向禁用，HTTPS证书链/主机名验证默认强制；明文HTTP必须显式unsafe opt-in。
- 告警失败不回滚Condition/taint。至少一次保证仅覆盖成功fsync入outbox/pending的事件；磁盘不可写会设置durability-lost/degraded，而不会虚假承诺完整历史。

所有破坏性工具先显示精确目标、生成校验和备份并要求当前`kube-system` UID确认。它们不使用通配删除、`kubectl delete all`、Namespace级删除或强制finalizer。默认卸载保留Condition、taint、fence、日志和数据；状态清理、旧状态迁移、lock释放、anchor恢复和完整Primus-SaFE清理是互相独立的人工门禁。
