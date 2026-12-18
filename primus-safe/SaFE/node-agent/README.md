# Primus Node Agent

这是一个可独立构建、测试和迁移到单独仓库的 HCU 节点健康 Agent。构建上下文只能是本目录；Go 代码不引用 SaFE 的 `apis`、`common` 或 `utils` 模块。

同一套源码和镜像提供两种互斥部署形态：

- `standalone`：不需要 Helm、Fault CRD 或 resource-manager。Agent 管理当前活动故障的 Kubernetes `NodeCondition`，只为策略中明确标记 `action: taint` 的检查维护 `primus-safe.<ID>=primus-node-agent:NoSchedule`，并可发送持久化 HTTP Webhook 告警。
- `integrated`：保留 Primus-SaFE 原有协作路径。Agent 只管理 `NodeCondition`；resource-manager 根据 `primus-safe-fault` 创建 Fault 并管理原版 taint。该形态不读取 Webhook Secret，也不启动告警队列或直接 taint writer。

`DEPLOYMENT_MODE` 必须显式为 `standalone` 或 `integrated`。安装器通过 cluster UID、唯一 anchor、每节点 fence 和 mode lock 阻止两个形态并存。

## 运行语义

- 脚本退出 `0`：最近一次有效检查健康；删除该 ID 且 `Reason=PrimusNodeAgentCheckFailed` 的自有 Condition。standalone 同时精确删除该 ID 的自有 taint。
- 脚本退出 `1`：达到连续失败阈值后写入活动故障 Condition；standalone 仅按 `action: taint` 添加自有 taint。
- 脚本退出 `2`、超时、信号终止或异常退出：只写 `execution-errors.jsonl`，不创建/恢复故障、不解除已有 Condition 或 taint、不发送故障告警。

Condition 不保存健康历史：不存在该 Condition 表示最近一次有效检查健康。执行异常、FSM、transition WAL、Webhook outbox/dead-letter 和日志均按动态 Node 名持久化在共享根目录的独立子目录中。

检查输出写入 Condition/WAL 前使用 4096 字节前缀预算，并在完整 UTF-8 字符边界截断；升级时只对旧版 2048 字节恰好切断多字节字符形成的 WAL 提供严格兼容恢复，不放宽其他不可变事务字段。

## 快速入口

- 无 Helm 独立使用：[deploy/standalone/README.md](deploy/standalone/README.md)
- 完整 Primus-SaFE 集成：[deploy/integrated/README.md](deploy/integrated/README.md)
- 架构与所有权：[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)
- 权限和运维边界：[docs/SECURITY-AND-OPERATIONS.md](docs/SECURITY-AND-OPERATIONS.md)
- 脚本命令来源清单：[docs/SCRIPT-COMMAND-INVENTORY.md](docs/SCRIPT-COMMAND-INVENTORY.md)

standalone 最短流程：

```bash
# 任一安装了 Docker 的节点：只构建一次
cd SaFE/node-agent
bash deploy/standalone/build-bundle.sh

# 每个目标节点：加载同一个 tar
bash deploy/standalone/load-image.sh --tar build-output/primus-node-agent-<hash>.tar --runtime docker

# 控制节点：namespace、共享根目录和三个节点镜像均已人工准备后
cd deploy/standalone
cp node-agent.env.example node-agent.env
vi node-agent.env
bash install.sh --dry-run
bash install.sh
```

安装器不会创建或删除 Namespace，也不会修改共享根目录或安装宿主机厂商工具。Node Agent 把每节点状态树的目录设为 `0755`、普通文件设为 `0644`，普通用户可读取和复制日志、FSM、WAL、pending、Webhook 队列与锁，但不可写入或删除。迁移前会拒绝符号链接、硬链接、特殊文件、非 Agent UID 所有者和组/其他用户可写目录，且不会执行递归 `chmod`。默认卸载保留 NodeCondition、taint、fence、共享日志和其他 Primus-SaFE 数据；状态清理和锁释放是独立的显式确认命令。

## 开发验证

```bash
cd SaFE/node-agent
bash hack/verify.sh

# 证明模块不读取父仓库
tmp=$(mktemp -d)
cp -a . "$tmp/node-agent"
(cd "$tmp/node-agent" && GOWORK=off go test ./... && GOWORK=off go vet ./...)
```

### run_nhc 检测

`sys_run_nhc_211` 默认开启，启动后先检查一次，之后默认每 20 分钟执行。在 Addon 部署 YAML 中可用
`node_agent.nhc_interval_minutes` 调整周期（正整数，单位分钟）。宿主机需预装
`/usr/local/bin/run_nhc`。程序缺失或不可执行时，211 记录执行错误，其他检查继续运行。

修改 `pkg/monitors/nhc_result.py` 的 `filter_findings()` 或文件顶部的三个规则即可调整上报内容。
可以用 `python3 pkg/monitors/nhc_result.py --parse-log /path/to/run_nhc.log` 验证旧日志。
原始输出保留在节点运行目录的 `nhc/run_nhc.log`，每次最多 8 MiB，只保留最近一次。
全部过滤时只记录本次观测，不上报故障或恢复。手动批量检测通过 `run_all.sh --include-nhc` 选用。

权威脚本只有 `pkg/monitors/scripts/` 中的 60 项 HCU 检查和 `run_all.sh`；权威配置是 `config/monitors.yaml` 与 `config/fault-policy.yaml`。Chart 内嵌副本和父 `fault.yaml` 必须由 `hack/config_tool.py` 生成并通过一致性校验。
模块内默认验证使用 `hack/verify.sh`，它不读取 Node Agent 目录之外的文件。仅在当前仍嵌入 Primus-SaFE 仓库时，另行执行 `hack/verify-integrated-parent.sh --parent-fault <父项目 fault.yaml 绝对路径>` 检查父 Chart 兼容性。
